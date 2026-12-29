package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/daemon"
	"github.com/wlsdn020416/cera/internal/engine"
	"github.com/wlsdn020416/cera/internal/update"
)

// 업데이트. 확인·검증·설치는 internal/update가 하고, 여기서는 화면과 데몬에 잇는다.
// 상태가 바뀔 때마다 "cera:update" 이벤트로 update.Status 전체를 보낸다(새 버전, 진행, 오류, 설치 결과).

func (a *App) newUpdater() *update.Service {
	return update.New(update.Config{
		Version: version,
		Root:    filepath.Join(daemon.DefaultHome(), "update"),
		Busy: func(ctx context.Context, last bool) error {
			if err := a.work.check(last); err != nil {
				return err
			}
			err := daemonBusy(ctx, api.DefaultPath())
			if err != nil && last {
				a.work.unlock()
			}
			return err
		},
		Unlock:   a.work.unlock,
		Quit:     func() { runtime.Quit(a.ctx) },
		OnChange: func(st update.Status) { runtime.EventsEmit(a.ctx, "cera:update", st) },
	})
}

// UpdateStatus는 지금 버전, 새 버전, 설치 진행, 지난 설치 결과다.
func (a *App) UpdateStatus() update.Status { return a.updater.Status() }

// CheckUpdate는 지금 새 버전을 확인한다. 실패는 결과의 check_error에 담긴다.
func (a *App) CheckUpdate() update.Status { return a.updater.Check(a.ctx) }

// SetAutoUpdateCheck는 자동 확인을 켜고 끈다.
func (a *App) SetAutoUpdateCheck(on bool) error { return a.updater.SetAutoCheck(on) }

// InstallUpdate는 새 버전을 받아 설치하고 앱을 다시 켠다. 시작할 수 없으면 이유를 돌려준다.
func (a *App) InstallUpdate() error { return a.updater.Install(a.ctx) }

// CancelUpdate는 앱이 꺼지기 전까지의 설치를 취소한다.
func (a *App) CancelUpdate() { a.updater.Cancel() }

// OpenUpdatePage는 다운로드 페이지를 브라우저로 연다.
func (a *App) OpenUpdatePage() {
	page := update.DownloadPage
	if r := a.updater.Status().Release; r != nil {
		page = r.PageURL
	}
	runtime.BrowserOpenURL(a.ctx, page)
}

// ---- 작업 중 설치 막기 ----

// 끝날 때까지 데몬 기록에 보이지 않는 요청들이다. 이 창에서 보낸 것을 직접 센다.
var longCalls = map[string]string{
	"goal.chat":   "답변을 기다리는 중입니다",
	"goal.design": "단계를 나누는 중입니다",
	"plan.create": "계획을 세우는 중입니다",
	"stage.plan":  "계획을 세우는 중입니다",
	"run.start":   "실행을 시작하는 중입니다",
	"run.land":    "결과를 합치는 중입니다",
	"run.sync":    "최신 내용을 받아오는 중입니다",
	"task.decide": "승인·반려를 처리하는 중입니다",
	"task.retry":  "작업을 다시 시작하는 중입니다",
}

// workGate는 이 창의 진행 중인 요청을 세고, 설치하려고 앱을 끄기 직전에는 새 요청을 막는다.
type workGate struct {
	mu     sync.Mutex
	active map[string]int
	locked bool
}

func (g *workGate) begin(method string) (end func(), err error) {
	if _, ok := longCalls[method]; !ok {
		return func() {}, nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.locked {
		return nil, errors.New("업데이트를 설치하고 있습니다")
	}
	if g.active == nil {
		g.active = map[string]int{}
	}
	g.active[method]++
	return func() {
		g.mu.Lock()
		g.active[method]--
		g.mu.Unlock()
	}, nil
}

// check는 진행 중인 요청이 있으면 이유를 돌려준다. 없고 lock이면 잠근다.
func (g *workGate) check(lock bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	for method, n := range g.active {
		if n > 0 {
			return blocked(longCalls[method])
		}
	}
	g.locked = lock
	return nil
}

func (g *workGate) unlock() {
	g.mu.Lock()
	g.locked = false
	g.mu.Unlock()
}

func blocked(why string) error { return fmt.Errorf("%s. 끝난 뒤 설치하세요", why) }

// daemonBusy는 데몬에 진행 중인 일이 있으면 이유를 돌려준다. 데몬이 없으면 진행 중인 일도 없다.
func daemonBusy(ctx context.Context, socket string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cli, err := api.Dial(ctx, socket)
	if errors.Is(err, api.ErrNotRunning) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("진행 중인 작업을 확인하지 못했습니다: %w", err)
	}
	defer cli.Close()
	return clientBusy(ctx, cli)
}

func clientBusy(ctx context.Context, cli *api.Client) error {
	fail := func(err error) error {
		return fmt.Errorf("진행 중인 작업을 확인하지 못했습니다: %w", err)
	}
	var st daemon.State
	if err := cli.Call(ctx, "state.get", map[string]any{}, &st); err != nil {
		return fail(err)
	}
	// 충돌 해결처럼 작업 목록에 없는 작업자도 여기서 걸린다.
	for _, w := range st.Workers {
		if w.Status == "working" {
			return blocked("작업 중인 터미널이 있습니다")
		}
	}
	var projects []string
	if err := cli.Call(ctx, "project.list", nil, &projects); err != nil {
		return fail(err)
	}
	for _, p := range projects {
		var runs []daemon.RunView
		err := cli.Call(ctx, "run.list", map[string]any{"project": p}, &runs)
		if api.IsKind(err, "not_found") || api.IsKind(err, "not_git") {
			continue // 폴더가 없어졌거나 저장소가 아니면 실행도 돌 수 없다
		}
		if err != nil {
			return fail(fmt.Errorf("%s: %w", filepath.Base(p), err))
		}
		if why := runsBusy(runs); why != "" {
			return blocked(filepath.Base(p) + ": " + why)
		}
	}
	return nil
}

// runsBusy는 진행 중인 실행이나, 멈춘 실행에 남은 작업·검사·병합을 찾는다.
func runsBusy(runs []daemon.RunView) string {
	for _, r := range runs {
		if r.State == "running" || r.State == "queued" {
			return fmt.Sprintf("실행 #%d 진행 중", r.ID)
		}
		for _, t := range r.Tasks {
			switch t.State {
			case engine.StDispatched, engine.StWorking, engine.StReported:
				return fmt.Sprintf("작업 %d 진행 중", t.ID)
			case engine.StTesting:
				return fmt.Sprintf("작업 %d 검사 중", t.ID)
			case engine.StMerging:
				return fmt.Sprintf("작업 %d 병합 중", t.ID)
			}
		}
	}
	return ""
}

// ---- 설치 도우미 ----

// updateHelper는 도우미로 켰으면 설치를 마치고 true를 돌려준다. 화면은 띄우지 않는다.
func updateHelper(args []string) bool {
	if len(args) < 2 || args[1] != update.HelperArg {
		return false
	}
	if err := update.RunHelper(context.Background(), args[2:], func(ctx context.Context) error {
		return stopDaemon(ctx, api.DefaultPath())
	}); err != nil {
		println("Error:", err.Error())
	}
	return true
}

// stopDaemon은 진행 중인 일이 없을 때만 데몬을 멈추고, 프로세스가 끝날 때까지 기다린다.
// 확인과 종료를 한 연결에서 바로 이어서 한다. 터미널의 에이전트는 hc에서 계속 돈다.
func stopDaemon(ctx context.Context, socket string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cli, err := api.Dial(ctx, socket)
	if errors.Is(err, api.ErrNotRunning) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("데몬에 연결하지 못했습니다: %w", err)
	}
	defer cli.Close()
	var st daemon.Status
	if err := cli.Call(ctx, "daemon.status", nil, &st); err != nil {
		return fmt.Errorf("데몬 상태를 확인하지 못했습니다: %w", err)
	}
	if err := clientBusy(ctx, cli); err != nil {
		return err
	}
	if err := cli.Call(ctx, "daemon.stop", nil, nil); err != nil && !strings.Contains(err.Error(), "closed") {
		return fmt.Errorf("데몬을 멈추지 못했습니다: %w", err)
	}
	for update.ProcessAlive(st.PID) {
		select {
		case <-ctx.Done():
			return errors.New("데몬이 종료되지 않았습니다")
		case <-time.After(100 * time.Millisecond):
		}
	}
	return nil
}
