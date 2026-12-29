package daemon

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
)

// 다른 연결(CLI)의 긴 요청이 끝나기 전에는 막을 수 없고, 막은 연결이 끊기면 풀린다.
func TestHoldForUpdate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d := New(Config{Socket: gateSocket(t), Home: t.TempDir()})
	d.stop = cancel
	s := api.NewServer()
	s.Begin = d.gate.Begin
	d.routes(s)
	started, finish := make(chan struct{}), make(chan struct{})
	s.Handle("run.land", func(context.Context, *api.Conn, json.RawMessage) (any, error) {
		started <- struct{}{}
		<-finish
		return true, nil
	})
	l, err := api.Listen(d.cfg.Socket)
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan struct{})
	go func(l net.Listener) { defer close(served); _ = s.Serve(ctx, l) }(l)
	defer func() { cancel(); <-served }()
	dial := func() *api.Client {
		c, err := api.Dial(ctx, d.cfg.Socket)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	cli, helper := dial(), dial()
	busy := func() string {
		var st Status
		if err := helper.Call(ctx, "daemon.status", nil, &st); err != nil {
			t.Fatal(err)
		}
		return st.Busy
	}
	landed := make(chan error, 1)
	go func() { landed <- cli.Call(ctx, "run.land", nil, nil) }()
	<-started
	if err := helper.Call(ctx, "daemon.hold", nil, nil); !api.IsKind(err, "busy") || busy() == "" {
		t.Fatalf("합치는 중에 막았다: %v", err)
	}
	finish <- struct{}{}
	if err := <-landed; err != nil {
		t.Fatal(err)
	}
	if err := helper.Call(ctx, "daemon.hold", nil, nil); err != nil || busy() != "" {
		t.Fatal(err)
	}
	if err := cli.Call(ctx, "run.land", nil, nil); !api.IsKind(err, "updating") {
		t.Fatalf("설치 중에 합치기를 시작했다: %v", err)
	}
	helper.Close()
	for ctx.Err() == nil { // 도우미가 꺼지면 다시 받는다
		end, err := d.gate.Begin("run.land")
		if err == nil {
			end()
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("도우미가 꺼졌는데 풀리지 않았다")
}

func gateSocket(t *testing.T) string {
	if runtime.GOOS == "windows" {
		return `\\.\pipe\cera-gate-test-` + filepath.Base(t.TempDir())
	}
	dir, err := os.MkdirTemp("/tmp", "cera-g") // 소켓 경로는 짧아야 한다
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "s")
}
