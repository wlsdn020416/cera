package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/wlsdn020416/cera/internal/agents"
	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/daemon"
	"github.com/wlsdn020416/cera/internal/engine"
	"github.com/wlsdn020416/cera/internal/envsetup"
	"github.com/wlsdn020416/cera/internal/judge"
	"github.com/wlsdn020416/cera/internal/quota"
	"github.com/wlsdn020416/cera/internal/skillshare"
	"github.com/wlsdn020416/cera/internal/store"
	"github.com/wlsdn020416/cera/internal/update"
)

// App은 화면(프론트엔드)과 데몬, hc 사이의 다리다.
// 상태와 요청은 데몬을 거친다. 터미널 화면은 앱 안에 그리지 않고 진짜 터미널 창(Windows Terminal)을 열어 hc에 붙인다.
//
// 화면으로 보내는 이벤트:
//   - "cera:event"        데몬 실시간 알림(daemon liveEvent JSON 그대로)
//   - "cera:connection"   {connected bool, error string}
//   - "cera:update"       업데이트 상태 전체(update.Status)
type App struct {
	ctx context.Context

	mu    sync.Mutex
	cli   *api.Client
	notes notifier
	setup *envsetup.Checker

	work    daemon.Gate
	updater *update.Service
}

func NewApp() *App {
	a := &App{setup: envsetup.New(openWindow)}
	a.updater = a.newUpdater()
	return a
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.updater.Start(ctx)
}

// domReady는 화면이 떴을 때다. 방금 설치한 버전이 제대로 켜졌다고 도우미에게 알린다.
func (a *App) domReady(context.Context) { a.updater.Confirm() }

func (a *App) shutdown(ctx context.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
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
			runtime.EventsEmit(a.ctx, "cera:connection", map[string]any{"connected": false, "error": "데몬 연결이 끊겼습니다"})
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

// findCera는 데몬을 띄울 cera 실행 파일을 찾는다: CERA_BIN, 앱 옆(설치된 앱), 개발 중이면 저장소 bin/, PATH.
func findCera() string {
	exe, _ := os.Executable()
	return findCeraFor(exe)
}

// findCeraFor는 앱 자신(self)은 고르지 않는다. 대소문자를 구분하지 않는 파일시스템에서 앱 이름이 Cera이면
// cera로도 열려서, 앱이 데몬 대신 자기 자신을 끝없이 띄우게 된다.
func findCeraFor(self string) string {
	name := "cera"
	if os.PathSeparator == '\\' {
		name = "cera.exe"
	}
	if p := os.Getenv("CERA_BIN"); p != "" && !sameFile(p, self) {
		return p
	}
	if self != "" {
		dir := filepath.Dir(self)
		if p := filepath.Join(dir, name); fileExists(p) && !sameFile(p, self) {
			return p
		}
		for d := dir; ; d = filepath.Dir(d) {
			if p := filepath.Join(d, "bin", name); fileExists(p) && fileExists(filepath.Join(d, "go.mod")) && !sameFile(p, self) {
				return p
			}
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	if p, err := exec.LookPath(name); err == nil && !sameFile(p, self) {
		return p
	}
	return ""
}

func sameFile(a, b string) bool {
	x, errA := os.Stat(a)
	y, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(x, y)
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// ---- 실행·작업(엔진) ----

func (a *App) call(timeout time.Duration, method string, params any, out any) error {
	end, err := a.work.Begin(method)
	if err != nil {
		return err
	}
	defer end()
	cli, err := a.client()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(a.ctx, timeout)
	defer cancel()
	return cli.Call(ctx, method, params, out)
}

func (a *App) AgentSettings() (agents.Settings, error) {
	var out agents.Settings
	err := a.call(15*time.Second, "agents.get", nil, &out)
	return out, err
}

func (a *App) SetAgentSettings(settings agents.Settings) error {
	return a.call(15*time.Second, "agents.set", settings, nil)
}

// Quota는 데몬이 보관한 Claude와 Codex의 사용 한도다. 새로 조회하지 않는다.
func (a *App) Quota() ([]quota.Agent, error) {
	var out []quota.Agent
	err := a.call(15*time.Second, "quota.get", nil, &out)
	return out, err
}

// RefreshQuota는 Codex를 조회한 뒤 전체 사용 한도를 돌려준다. force가 아니면 5분 동안 보관한 값을 쓴다.
func (a *App) RefreshQuota(force bool) ([]quota.Agent, error) {
	var out []quota.Agent
	err := a.call(20*time.Second, "quota.refresh", map[string]any{"force": force}, &out)
	return out, err
}

// Language는 화면에서 고른 값(system, ko, en)을 돌려준다.
func (a *App) Language() (string, error) {
	var choice string
	err := a.call(15*time.Second, "language.get", nil, &choice)
	return choice, err
}

// SetLanguage는 화면이 시스템 언어까지 확인한 결과를 함께 저장한다.
func (a *App) SetLanguage(choice, resolved string) error {
	return a.call(15*time.Second, "language.set", map[string]string{"choice": choice, "resolved": resolved}, nil)
}

// Runs는 프로젝트의 최근 실행과 작업이다.
func (a *App) Runs(project string) ([]daemon.RunView, error) {
	var out []daemon.RunView
	err := a.call(time.Minute, "run.list", map[string]any{"project": project}, &out)
	return out, err
}

// ArchivedRuns는 목록에서 치운 실행이다.
func (a *App) ArchivedRuns(project string) ([]daemon.RunView, error) {
	var out []daemon.RunView
	err := a.call(time.Minute, "run.list", map[string]any{"project": project, "archived": true}, &out)
	return out, err
}

// ArchiveRuns는 끝난 실행이나 초안을 목록에서 치우거나 되돌린다(기록은 남는다).
func (a *App) ArchiveRuns(project string, runs []int64, archived bool) error {
	return a.call(20*time.Second, "run.archive", map[string]any{"project": project, "runs": runs, "archived": archived}, nil)
}

// GoalChat은 목표를 다듬는 대화에 답한다. chat은 화면이 만든 대화 ID.
func (a *App) GoalChat(project, chat string, messages []judge.ChatMessage) (daemon.ChatView, error) {
	var out daemon.ChatView
	err := a.call(3*time.Minute, "goal.chat", map[string]any{"project": project, "chat": chat, "messages": messages}, &out)
	return out, err
}

// Plan은 목표로 계획을 세운다(판단 호출, 수십 초). key는 화면이 만든 멱등성 키, chat은 목표를 다듬은 대화 ID(없으면 "").
func (a *App) Plan(project, goal, key, chat string) (daemon.RunView, error) {
	var out daemon.RunView
	err := a.call(10*time.Minute, "plan.create", map[string]any{"project": project, "goal": goal, "key": key, "chat": chat}, &out)
	return out, err
}

// EditPlan은 초안의 작업을 수정·삭제·병합하고 새 목록을 돌려준다.
func (a *App) EditPlan(project string, run int64, edit engine.PlanEdit) (daemon.RunView, error) {
	var out daemon.RunView
	err := a.call(time.Minute, "plan.edit", map[string]any{"project": project, "run": run, "edit": edit}, &out)
	return out, err
}

// Concurrency는 프로젝트의 동시 작업 수다.
func (a *App) Concurrency(project string) (int, error) {
	var out int
	err := a.call(time.Minute, "concurrency.get", map[string]any{"project": project}, &out)
	return out, err
}

// SetConcurrency는 다음 배정부터 적용할 동시 작업 수를 저장한다.
func (a *App) SetConcurrency(project string, concurrency int) (int, error) {
	var out int
	err := a.call(time.Minute, "concurrency.set", map[string]any{"project": project, "concurrency": concurrency}, &out)
	return out, err
}

// StartPlannedRun은 화면에서 명시적으로 선택한 이번 실행의 정책을 전달한다.
func (a *App) StartPlannedRun(project string, run int64, auto bool) (daemon.RunView, error) {
	var out daemon.RunView
	err := a.call(time.Minute, "run.start", map[string]any{"project": project, "run": run, "auto_merge": auto}, &out)
	return out, err
}

// Branches는 고를 수 있는 로컬 브랜치와 지금 체크아웃된 브랜치다. run이 초안이면 새 브랜치 이름도 제안한다(0이면 생략).
func (a *App) Branches(project string, run int64) (engine.BranchView, error) {
	var out engine.BranchView
	err := a.call(30*time.Second, "branch.list", map[string]any{"project": project, "run": run}, &out)
	return out, err
}

// StartRunOnBranch는 합칠 브랜치를 골라 계획을 확정하고 실행한다. 브랜치를 쓸 수 없으면 오류이고 계획은 초안으로 남는다.
func (a *App) StartRunOnBranch(project string, run int64, auto bool, branch engine.BranchChoice) (daemon.RunView, error) {
	var out daemon.RunView
	err := a.call(time.Minute, "run.start", map[string]any{"project": project, "run": run, "auto_merge": auto, "branch": branch}, &out)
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

// SyncRun은 합칠 브랜치의 최신 내용을 실행 브랜치로 받아온다. 충돌이면 agent로 해결 작업자를 띄운다.
func (a *App) SyncRun(project string, run int64, agent string) (daemon.SyncResult, error) {
	var out daemon.SyncResult
	err := a.call(2*time.Minute, "run.sync", map[string]any{"project": project, "run": run, "agent": agent}, &out)
	return out, err
}

// AbortSync는 받아오던 병합을 취소한다.
func (a *App) AbortSync(project string, run int64) error {
	return a.call(time.Minute, "run.sync_abort", map[string]any{"project": project, "run": run}, nil)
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

func (a *App) SwitchAgent(project string, task int64, attempt int, agent string) (store.TaskRow, error) {
	var out store.TaskRow
	err := a.call(time.Minute, "task.switch", map[string]any{"project": project, "task": task, "attempt": attempt, "agent": agent}, &out)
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

// Cost는 작업자와 판단 호출에 쓴 토큰이다. run이 0이면 가장 최근 실행.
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

// CheckSetup은 Cera가 쓰는 프로그램의 설치·로그인 상태다. 데몬이 없어도 동작한다.
func (a *App) CheckSetup() []envsetup.Item { return a.setup.Check(a.ctx) }

// FixSetup은 항목 하나를 한 단계 설정하고 새 상태를 돌려준다. 실행할 명령은 화면이 아니라 envsetup이 정한다.
func (a *App) FixSetup(id string) ([]envsetup.Item, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 20*time.Minute)
	defer cancel()
	if err := a.setup.Fix(ctx, id); err != nil {
		return nil, err
	}
	return a.setup.Check(ctx), nil
}

// Skills는 AI 도구별 스킬 표와 skillshare로 동기화하면 바뀔 내용이다.
func (a *App) Skills() (skillshare.View, error) {
	var out skillshare.View
	err := a.call(30*time.Second, "skills.get", map[string]any{}, &out)
	return out, err
}

// SyncSkills는 화면에서 확인한 내용(key)이 그대로일 때만 동기화한다.
func (a *App) SyncSkills(key string) (skillshare.View, error) {
	var out skillshare.View
	err := a.call(90*time.Second, "skills.sync", map[string]any{"key": key}, &out)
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

// Goals는 프로젝트의 큰 목표와 진행 상황이다.
func (a *App) Goals(project string) ([]daemon.GoalView, error) {
	var out []daemon.GoalView
	err := a.call(20*time.Second, "goal.list", map[string]any{"project": project}, &out)
	return out, err
}

// DesignGoal은 큰 목표를 단계로 나눈 초안을 만든다(판단 호출, 수십 초). docs는 함께 읽을 문서 경로.
func (a *App) DesignGoal(project, goal string, docs []string, key string) (daemon.GoalView, error) {
	var out daemon.GoalView
	err := a.call(10*time.Minute, "goal.design", map[string]any{"project": project, "goal": goal, "docs": docs, "key": key}, &out)
	return out, err
}

// SaveGoal은 고친 단계를 저장하고 확정한다.
func (a *App) SaveGoal(project string, goal int64, title string, stages []store.StageInput) (daemon.GoalView, error) {
	var out daemon.GoalView
	err := a.call(20*time.Second, "goal.save", map[string]any{"project": project, "goal": goal, "title": title, "stages": stages}, &out)
	return out, err
}

// ArchiveGoal은 큰 목표를 목록에서 뺀다(실행 기록은 남는다).
func (a *App) ArchiveGoal(project string, goal int64) error {
	return a.call(20*time.Second, "goal.archive", map[string]any{"project": project, "goal": goal}, nil)
}

// StageDone은 단계를 완료로 표시하거나 되돌린다.
func (a *App) StageDone(project string, stage int64, done bool) (daemon.GoalView, error) {
	var out daemon.GoalView
	err := a.call(20*time.Second, "stage.done", map[string]any{"project": project, "stage": stage, "done": done}, &out)
	return out, err
}

// PlanStage는 단계 하나를 작업으로 나눈다(판단 호출, 수십 초).
func (a *App) PlanStage(project string, stage int64, key string) (daemon.RunView, error) {
	var out daemon.RunView
	err := a.call(10*time.Minute, "stage.plan", map[string]any{"project": project, "stage": stage, "key": key}, &out)
	return out, err
}

// PickDocs는 프로젝트 폴더에서 문서를 고르는 창을 띄운다(취소하면 빈 목록).
func (a *App) PickDocs(project string) ([]string, error) {
	return runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{Title: "참고할 문서 고르기", DefaultDirectory: project})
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
