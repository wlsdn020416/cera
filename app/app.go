package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/daemon"
	"github.com/wlsdn020416/cera/internal/engine"
	"github.com/wlsdn020416/cera/internal/hc"
	"github.com/wlsdn020416/cera/internal/store"
)

// App은 화면(프론트엔드)과 데몬, hc 사이의 다리다.
// 상태와 프롬프트 전송은 데몬을 거치고, 터미널 화면은 hc에 보기 전용으로 직접 붙는다(설계 §10).
//
// 화면으로 보내는 이벤트:
//   - "cera:event"        데몬 실시간 알림(daemon liveEvent JSON 그대로)
//   - "cera:connection"   {connected bool, error string}
//   - "term:data"         {address, data(base64)} 16ms마다 모아서
//   - "term:closed"       {address, error}
type App struct {
	ctx context.Context

	mu      sync.Mutex
	cli     *api.Client
	hcc     *hc.Client
	watches map[string]*watch
}

type watch struct {
	stream *hc.Stream
	cancel context.CancelFunc
	input  bool // 직접 입력으로 붙었는지
}

func NewApp() *App { return &App{watches: map[string]*watch{}} }

func (a *App) startup(ctx context.Context) { a.ctx = ctx }

func (a *App) shutdown(ctx context.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, w := range a.watches {
		w.cancel()
		w.stream.Close()
	}
	if a.hcc != nil {
		a.hcc.Close()
	}
	if a.cli != nil {
		a.cli.Close() // 창을 닫아도 데몬은 계속 돈다
	}
}

// ConnInfo는 Connect 결과다.
type ConnInfo struct {
	DaemonVersion string   `json:"daemon_version"`
	Projects      []string `json:"projects"`
	Project       string   `json:"project"` // 처음 보여 줄 프로젝트(없으면 "")
}

// Connect는 데몬에 연결하고(없으면 띄움) 실시간 알림을 구독한다. 이미 연결돼 있으면 그대로 쓴다.
func (a *App) Connect() (ConnInfo, error) {
	cli, err := a.client()
	if err != nil {
		return ConnInfo{}, err
	}
	var info ConnInfo
	var st daemon.Status
	if err := cli.Call(a.ctx, "daemon.status", nil, &st); err != nil {
		return info, err
	}
	info.DaemonVersion, info.Projects = st.Version, st.Projects
	if info.Projects == nil {
		info.Projects = []string{}
	}
	if len(st.Projects) > 0 {
		info.Project = st.Projects[0]
	}
	return info, nil
}

func (a *App) client() (*api.Client, error) {
	a.mu.Lock()
	if a.cli != nil {
		select {
		case <-a.cli.Done():
			a.cli = nil
		default:
			c := a.cli
			a.mu.Unlock()
			return c, nil
		}
	}
	a.mu.Unlock()

	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	cli, err := api.Connect(ctx, findCera(), daemon.DefaultHome())
	if err != nil {
		runtime.EventsEmit(a.ctx, "cera:connection", map[string]any{"connected": false, "error": err.Error()})
		return nil, err
	}
	if err := cli.Call(ctx, "events.subscribe", nil, nil); err != nil {
		cli.Close()
		return nil, err
	}
	a.mu.Lock()
	if a.cli != nil { // 동시에 연결한 다른 호출이 먼저 끝났다
		old := a.cli
		a.mu.Unlock()
		cli.Close()
		return old, nil
	}
	a.cli = cli
	a.mu.Unlock()
	runtime.EventsEmit(a.ctx, "cera:connection", map[string]any{"connected": true})
	go a.forward(cli)
	return cli, nil
}

// forward는 데몬 알림을 화면 이벤트로 넘긴다. 연결이 끊기면 알린다(화면이 Connect를 다시 부른다).
func (a *App) forward(cli *api.Client) {
	for {
		select {
		case n := <-cli.Notices():
			if n.Method == "event" {
				runtime.EventsEmit(a.ctx, "cera:event", json.RawMessage(n.Params))
			}
		case <-cli.Done():
			runtime.EventsEmit(a.ctx, "cera:connection", map[string]any{"connected": false, "error": "daemon connection closed"})
			return
		}
	}
}

// State는 프로젝트의 작업과 작업자를 돌려준다. all이면 Cera가 띄우지 않은 hc 터미널도 넣는다.
func (a *App) State(project string, all bool) (daemon.State, error) {
	var st daemon.State
	cli, err := a.client()
	if err != nil {
		return st, err
	}
	err = cli.Call(a.ctx, "state.get", map[string]any{"project": project, "all": all}, &st)
	return st, err
}

// Send는 작업자에게 프롬프트를 보낸다. key는 화면이 만든 멱등성 키(같은 키는 한 번만 전송).
func (a *App) Send(address, text, key string) (daemon.SendResult, error) {
	var r daemon.SendResult
	cli, err := a.client()
	if err != nil {
		return r, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	err = cli.Call(ctx, "worker.send", map[string]any{"address": address, "text": text, "key": key}, &r)
	return r, err
}

// TermInfo는 Watch 결과다. 보기 전용이라 화면은 이 크기를 따라야 한다.
type TermInfo struct {
	Address string `json:"address"`
	Cols    int    `json:"cols"`
	Rows    int    `json:"rows"`
}

// Watch는 터미널에 보기 전용으로 붙어 출력을 "term:data"로 보낸다. 이미 보고 있으면 다시 붙는다.
// input이면 직접 입력할 수 있게 붙는다(사람이 켰을 때만). 터미널의 지금 크기를 그대로 써서 화면을 바꾸지 않는다.
func (a *App) Watch(address string, input bool) (TermInfo, error) {
	a.Unwatch(address)
	c, err := a.hc()
	if err != nil {
		return TermInfo{}, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	var st *hc.Stream
	if input {
		t, gerr := c.Get(ctx, address)
		if gerr != nil {
			cancel()
			return TermInfo{}, gerr
		}
		st, err = c.AttachInput(ctx, address, 2000, t.Cols, t.Rows)
	} else {
		st, err = c.Attach(ctx, address, 2000)
	}
	cancel()
	if err != nil {
		return TermInfo{}, err
	}
	wctx, wcancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	a.watches[address] = &watch{stream: st, cancel: wcancel, input: input}
	a.mu.Unlock()
	go a.pump(wctx, address, st)
	return TermInfo{Address: address, Cols: st.Terminal.Cols, Rows: st.Terminal.Rows}, nil
}

// TermInput은 직접 입력 중인 터미널에 글자·키 바이트를 보낸다(Watch(address, true)로 붙은 경우만).
func (a *App) TermInput(address, data string) error {
	a.mu.Lock()
	w := a.watches[address]
	a.mu.Unlock()
	if w == nil || !w.input {
		return errors.New("직접 입력이 켜져 있지 않습니다")
	}
	w.stream.Write([]byte(data))
	return nil
}

// Unwatch는 보기를 끝낸다.
func (a *App) Unwatch(address string) {
	a.mu.Lock()
	w := a.watches[address]
	delete(a.watches, address)
	a.mu.Unlock()
	if w != nil {
		w.cancel()
		w.stream.Close()
	}
}

// pump는 출력을 16ms 단위로 모아 보낸다. 받는 만큼만 꺼내므로 hc 흐름 제어가 그대로 걸린다.
func (a *App) pump(ctx context.Context, address string, st *hc.Stream) {
	chunks := make(chan []byte)
	errc := make(chan error, 1)
	go func() {
		for {
			b, err := st.Next(ctx)
			if err != nil {
				errc <- err
				return
			}
			select {
			case chunks <- b:
			case <-ctx.Done():
				return
			}
		}
	}()
	var buf []byte
	tick := time.NewTicker(16 * time.Millisecond)
	defer tick.Stop()
	flush := func() {
		if len(buf) > 0 {
			runtime.EventsEmit(a.ctx, "term:data", map[string]string{"address": address, "data": base64.StdEncoding.EncodeToString(buf)})
			buf = buf[:0]
		}
	}
	for {
		select {
		case b := <-chunks:
			buf = append(buf, b...)
			if len(buf) > 256<<10 {
				flush()
			}
		case <-tick.C:
			flush()
		case err := <-errc:
			flush()
			msg := ""
			if !errors.Is(err, context.Canceled) {
				msg = err.Error()
			}
			runtime.EventsEmit(a.ctx, "term:closed", map[string]string{"address": address, "error": msg})
			return
		case <-ctx.Done():
			return
		}
	}
}

// hc는 보기 전용 스트림에 쓸 hc 연결을 연다(데몬과 별개, 앱 하나에 하나).
func (a *App) hc() (*hc.Client, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hcc != nil {
		select {
		case <-a.hcc.Done():
			a.hcc = nil
		default:
			return a.hcc, nil
		}
	}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	c, err := hc.Dial(ctx, hc.Options{})
	if err != nil {
		return nil, err
	}
	a.hcc = c
	return c, nil
}

// findCera는 데몬을 띄울 cera 실행 파일을 찾는다: CERA_BIN, 앱 옆, 개발 중이면 저장소 bin/, PATH.
func findCera() string {
	name := "cera"
	if os.PathSeparator == '\\' {
		name = "cera.exe"
	}
	if p := os.Getenv("CERA_BIN"); p != "" {
		return p
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if p := filepath.Join(dir, name); fileExists(p) {
			return p
		}
		for d := dir; ; d = filepath.Dir(d) {
			if p := filepath.Join(d, "bin", name); fileExists(p) && fileExists(filepath.Join(d, "go.mod")) {
				return p
			}
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// ---- 실행·작업(엔진) ----

func (a *App) call(timeout time.Duration, method string, params any, out any) error {
	cli, err := a.client()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(a.ctx, timeout)
	defer cancel()
	return cli.Call(ctx, method, params, out)
}

// Runs는 프로젝트의 최근 실행과 작업이다.
func (a *App) Runs(project string) ([]daemon.RunView, error) {
	var out []daemon.RunView
	err := a.call(time.Minute, "run.list", map[string]any{"project": project}, &out)
	return out, err
}

// Plan은 목표로 계획을 세운다(판단 호출, 수십 초). key는 화면이 만든 멱등성 키.
func (a *App) Plan(project, goal, key string) (daemon.RunView, error) {
	var out daemon.RunView
	err := a.call(10*time.Minute, "plan.create", map[string]any{"project": project, "goal": goal, "key": key}, &out)
	return out, err
}

// StartRun은 계획을 확정하고 실행한다. StopRun은 새 배정을 멈춘다.
func (a *App) StartRun(project string, run int64) (daemon.RunView, error) {
	var out daemon.RunView
	err := a.call(time.Minute, "run.start", map[string]any{"project": project, "run": run}, &out)
	return out, err
}

func (a *App) LandPreview(project string, run int64) (daemon.LandPreview, error) {
	var out daemon.LandPreview
	err := a.call(30*time.Second, "run.land_preview", map[string]any{"project": project, "run": run}, &out)
	return out, err
}

func (a *App) Land(project string, run int64, cleanup bool, key string) (daemon.LandResult, error) {
	var out daemon.LandResult
	err := a.call(120*time.Second, "run.land", map[string]any{"project": project, "run": run, "cleanup": cleanup, "key": key}, &out)
	return out, err
}

func (a *App) StopRun(project string, run int64) (daemon.RunView, error) {
	var out daemon.RunView
	err := a.call(time.Minute, "run.stop", map[string]any{"project": project, "run": run}, &out)
	return out, err
}

// TaskDetail은 작업 상세(지시, 보고, 메시지, 기록)다.
func (a *App) TaskDetail(project string, task int64) (engine.TaskDetail, error) {
	var out engine.TaskDetail
	err := a.call(time.Minute, "task.get", map[string]any{"project": project, "task": task}, &out)
	return out, err
}

// TaskDiff는 작업 브랜치의 변경이다.
func (a *App) TaskDiff(project string, task int64) (engine.TaskDiff, error) {
	var out engine.TaskDiff
	err := a.call(time.Minute, "task.diff", map[string]any{"project": project, "task": task}, &out)
	return out, err
}

// TaskSend는 작업자에게 프롬프트를 보낸다.
func (a *App) TaskSend(project string, task int64, text, key string) (engine.SendResult, error) {
	var out engine.SendResult
	err := a.call(30*time.Second, "task.send", map[string]any{"project": project, "task": task, "text": text, "key": key}, &out)
	return out, err
}

// Decide는 승인(approve)·반려(reject)다.
func (a *App) Decide(project string, task int64, decision, comment, key string) (store.TaskRow, error) {
	var out store.TaskRow
	err := a.call(time.Minute, "task.decide", map[string]any{"project": project, "task": task, "decision": decision, "comment": comment, "key": key}, &out)
	return out, err
}

// Retry는 실패한 작업(failed, send_failed, timed_out)을 다음 시도로 다시 배정한다.
func (a *App) Retry(project string, task int64, key string) (store.TaskRow, error) {
	var out store.TaskRow
	err := a.call(time.Minute, "task.retry", map[string]any{"project": project, "task": task, "key": key}, &out)
	return out, err
}

// Answer는 막힘 배너의 [예]/[아니오]다. 데몬이 화면의 선택 창을 읽어 그 답으로 옮겨 누른다.
func (a *App) Answer(project string, task int64, answer, key string) error {
	return a.call(15*time.Second, "task.keys", map[string]any{"project": project, "task": task, "answer": answer, "key": key}, nil)
}

// Keys는 작업자 터미널에 논리 키를 보낸다(예: ["1"], ["y","enter"]).
func (a *App) Keys(project string, task int64, keys []string, key string) error {
	return a.call(15*time.Second, "task.keys", map[string]any{"project": project, "task": task, "keys": keys, "key": key}, nil)
}

// Cost는 꿀(작업자)·밀랍(판단 호출) 토큰이다. run이 0이면 가장 최근 실행.
func (a *App) Cost(project string, run int64) (daemon.CostView, error) {
	var out daemon.CostView
	err := a.call(30*time.Second, "cost.get", map[string]any{"project": project, "run": run}, &out)
	return out, err
}

// WorkerSettings는 작업자 설정과 이 PC의 스킬·플러그인·MCP 목록이다(refresh면 커넥터 목록을 새로 읽는다).
func (a *App) WorkerSettings(project string, refresh bool) (daemon.WorkerView, error) {
	var out daemon.WorkerView
	err := a.call(60*time.Second, "worker.get", map[string]any{"project": project, "refresh": refresh}, &out)
	return out, err
}

// SaveWorkerSettings는 작업자 설정을 저장한다(다음에 띄우는 작업자부터 적용).
func (a *App) SaveWorkerSettings(settings engine.WorkerSettings) (engine.WorkerSettings, error) {
	var out engine.WorkerSettings
	err := a.call(60*time.Second, "worker.set", map[string]any{"settings": settings}, &out)
	return out, err
}

// FolderInfo는 열려는 폴더의 상태다.
type FolderInfo struct {
	Path   string `json:"path"`
	Git    bool   `json:"git"`
	Commit bool   `json:"commit"`
	Cera   bool   `json:"cera"`
	// ClaudeTrusted: Claude Code가 이 폴더를 이미 신뢰하는지(아니면 처음 띄울 때 신뢰 창이 뜬다)
	ClaudeTrusted bool `json:"claude_trusted"`
}

// PickFolder는 폴더 고르기 창을 띄운다(취소하면 빈 문자열).
func (a *App) PickFolder() (string, error) {
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "프로젝트 폴더 열기"})
}

// CheckFolder는 폴더가 git 저장소인지, 첫 커밋이 있는지, 이미 cera 프로젝트인지 본다.
func (a *App) CheckFolder(path string) (FolderInfo, error) {
	var out FolderInfo
	err := a.call(20*time.Second, "folder.check", map[string]any{"path": path}, &out)
	return out, err
}

// GitInit은 git 저장소와 빈 첫 커밋을 만든다(사용자 파일은 커밋하지 않는다).
func (a *App) GitInit(path string) error {
	return a.call(40*time.Second, "folder.git_init", map[string]any{"path": path}, nil)
}

// OpenProject는 폴더를 cera 프로젝트로 등록한다(.cera 생성, .gitignore에 추가).
func (a *App) OpenProject(path string) (string, error) {
	var out struct {
		Project string `json:"project"`
	}
	err := a.call(20*time.Second, "project.open", map[string]any{"path": path, "init": true}, &out)
	return out.Project, err
}

// RemoveProject는 프로젝트를 cera 목록에서 뺀다(폴더와 .cera 기록은 남는다).
func (a *App) RemoveProject(path string) error {
	return a.call(20*time.Second, "project.remove", map[string]any{"path": path}, nil)
}

// StartSession은 프로젝트 폴더에서 에이전트·셸 터미널을 띄운다.
func (a *App) StartSession(spec daemon.SessionSpec) (daemon.Worker, error) {
	var out daemon.Worker
	err := a.call(30*time.Second, "session.start", spec, &out)
	return out, err
}

// StopSession은 앱에서 띄운 세션 터미널을 닫는다.
func (a *App) StopSession(address string) error {
	return a.call(15*time.Second, "session.stop", map[string]any{"address": address}, nil)
}

// TerminalKeys는 cera 터미널에 키를 보낸다(직접 입력).
func (a *App) TerminalKeys(address string, keys []string) error {
	return a.call(10*time.Second, "terminal.keys", map[string]any{"address": address, "keys": keys}, nil)
}

// TerminalTail은 cera 터미널의 마지막 화면 몇 줄이다(rm이면 끝난 터미널을 지운다).
func (a *App) TerminalTail(address string, rm bool) ([]string, error) {
	var out struct {
		Lines []string `json:"lines"`
	}
	err := a.call(15*time.Second, "terminal.tail", map[string]any{"address": address, "rm": rm}, &out)
	return out.Lines, err
}

// TerminalAnswer는 cera 터미널의 선택 창에 예/아니오로 답한다.
func (a *App) TerminalAnswer(address, answer string) error {
	return a.call(10*time.Second, "terminal.keys", map[string]any{"address": address, "answer": answer}, nil)
}
