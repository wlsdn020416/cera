package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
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
			if err := checkWork(&a.work, last); err != nil {
				return err
			}
			err := daemonBusy(ctx, api.DefaultPath())
			if err != nil && last {
				a.work.Unlock()
			}
			return err
		},
		Unlock:   a.work.Unlock,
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

// checkWork는 이 창에 진행 중인 요청이 있으면 이유를 돌려준다. 없고 lock이면 새 요청을 막는다.
func checkWork(g *daemon.Gate, lock bool) error {
	why := ""
	if lock {
		why = g.Lock()
	} else {
		why = g.Busy()
	}
	if why != "" {
		return blocked(why)
	}
	return nil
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
	var status daemon.Status
	if err := cli.Call(ctx, "daemon.status", nil, &status); err != nil {
		return fail(err)
	}
	if status.Busy != "" { // CLI나 다른 창이 보낸 계획·합치기
		return blocked(status.Busy)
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

// noMethod는 daemon.hold가 없는 이전 데몬인지다.
func noMethod(err error) bool {
	var e *api.Error
	return errors.As(err, &e) && e.Code == -32601
}

// stopDaemon은 진행 중인 일이 없을 때만 데몬을 멈추고, 프로세스가 끝날 때까지 기다린다.
// 새 요청 막기, 확인, 종료를 한 연결에서 이어서 한다. 터미널의 에이전트는 hc에서 계속 돈다.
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
	// 새 요청을 먼저 막고 확인해야 그 사이에 시작한 일을 놓치지 않는다. 여기서 실패하면 연결을 끊을 때 풀린다.
	if err := cli.Call(ctx, "daemon.hold", nil, nil); api.IsKind(err, "busy") {
		return blocked(err.Error())
	} else if err != nil && !noMethod(err) {
		return fmt.Errorf("데몬 요청을 막지 못했습니다: %w", err)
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
