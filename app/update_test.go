package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/daemon"
	"github.com/wlsdn020416/cera/internal/engine"
	"github.com/wlsdn020416/cera/internal/store"
)

func TestCheckWork(t *testing.T) {
	var g daemon.Gate
	end, err := g.Begin("plan.create")
	if err != nil {
		t.Fatal(err)
	}
	for _, lock := range []bool{false, true} {
		if err := checkWork(&g, lock); err == nil || !strings.Contains(err.Error(), "계획") {
			t.Fatalf("계획 중인데 설치를 막지 않았다: %v", err)
		}
	}
	end()
	if err := checkWork(&g, true); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Begin("run.start"); err == nil {
		t.Fatal("설치하려고 끄는 중에 실행을 시작했다")
	}
}

// CLI로 보낸 계획·합치기는 실행 목록에 없어도 데몬이 알려 준다.
func TestDaemonRequestBlocksInstall(t *testing.T) {
	socket, stopped := fakeDaemon(t, nil, nil, func(s *api.Server) {
		s.Handle("daemon.status", func(context.Context, *api.Conn, json.RawMessage) (any, error) {
			return daemon.Status{Busy: "결과를 합치는 중입니다"}, nil
		})
		s.Handle("daemon.hold", func(context.Context, *api.Conn, json.RawMessage) (any, error) {
			return nil, api.Errorf("busy", "결과를 합치는 중입니다")
		})
	})
	for _, err := range []error{daemonBusy(context.Background(), socket), stopDaemon(context.Background(), socket)} {
		if err == nil || !strings.Contains(err.Error(), "합치는 중") {
			t.Error(err)
		}
	}
	if *stopped {
		t.Error("합치는 중에 데몬을 껐다")
	}
}

// fakeDaemon은 정해진 실행 목록을 돌려주는 데몬이다. 실제 데몬은 건드리지 않는다.
func fakeDaemon(t *testing.T, workers []daemon.Worker, runs []daemon.RunView, more ...func(*api.Server)) (socket string, stopped *bool) {
	t.Helper()
	if runtime.GOOS == "windows" {
		socket = `\\.\pipe\cera-update-test-` + filepath.Base(t.TempDir())
	} else {
		dir, err := os.MkdirTemp("/tmp", "cera-up") // 소켓 경로는 짧아야 한다
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		socket = filepath.Join(dir, "s")
	}
	l, err := api.Listen(socket)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped = new(bool)
	s := api.NewServer()
	reply := func(method string, v any) {
		s.Handle(method, func(context.Context, *api.Conn, json.RawMessage) (any, error) { return v, nil })
	}
	reply("hello", api.HelloResult{Version: api.Version})
	reply("daemon.status", daemon.Status{})
	reply("state.get", daemon.State{Workers: workers})
	reply("project.list", []string{"/gone", "/p/shop"})
	s.Handle("run.list", func(_ context.Context, _ *api.Conn, p json.RawMessage) (any, error) {
		if strings.Contains(string(p), "gone") {
			return nil, api.Errorf("not_found", "project folder not found")
		}
		return runs, nil
	})
	s.Handle("daemon.stop", func(context.Context, *api.Conn, json.RawMessage) (any, error) {
		*stopped = true
		return map[string]bool{"stopping": true}, nil
	})
	for _, add := range more {
		add(s)
	}
	done := make(chan struct{})
	go func() { defer close(done); _ = s.Serve(ctx, l) }()
	t.Cleanup(func() { cancel(); <-done })
	return socket, stopped
}

func TestDaemonBusyBlocksInstall(t *testing.T) {
	run := func(state string, tasks ...string) []daemon.RunView {
		v := daemon.RunView{Run: store.Run{ID: 3, State: state}}
		for i, s := range tasks {
			v.Tasks = append(v.Tasks, store.TaskRow{ID: int64(i + 1), State: s})
		}
		return []daemon.RunView{v}
	}
	for name, c := range map[string]struct {
		workers []daemon.Worker
		runs    []daemon.RunView
		want    string // 비면 설치할 수 있다
	}{
		"쉬는 중":       {nil, append(run("done", engine.StMerged), run("draft", engine.StPlanned)...), ""},
		"멈춘 실행":      {nil, run("paused", engine.StFailed, engine.StWaitingUser), ""},
		"쉬는 터미널":     {[]daemon.Worker{{Status: "idle"}}, nil, ""},
		"실행 중":       {nil, run("running"), "shop: 실행 #3 진행 중"},
		"멈췄지만 남은 작업": {nil, run("paused", engine.StWorking), "작업 1 진행 중"},
		"검사 중":       {nil, run("paused", engine.StMerged, engine.StTesting), "작업 2 검사 중"},
		"병합 중":       {nil, run("paused", engine.StMerging), "작업 1 병합 중"},
		"충돌을 푸는 터미널": {[]daemon.Worker{{Status: "working"}}, nil, "터미널"},
	} {
		t.Run(name, func(t *testing.T) {
			socket, stopped := fakeDaemon(t, c.workers, c.runs)
			for what, err := range map[string]error{"확인": daemonBusy(context.Background(), socket), "종료": stopDaemon(context.Background(), socket)} {
				if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
					t.Errorf("%s: %v, want %q", what, err, c.want)
				}
			}
			if *stopped != (c.want == "") {
				t.Errorf("데몬 종료 = %v", *stopped)
			}
		})
	}
}

func TestNoDaemonIsNotBusy(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "none")
	if runtime.GOOS == "windows" {
		socket = `\\.\pipe\cera-update-test-none`
	}
	if err := daemonBusy(context.Background(), socket); err != nil {
		t.Fatal(err)
	}
	if err := stopDaemon(context.Background(), socket); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateHelperArgument(t *testing.T) {
	if updateHelper([]string{"cera-app"}) || updateHelper([]string{"cera-app", "-psn_0_1"}) {
		t.Fatal("평소처럼 켰는데 도우미로 돌았다")
	}
}
