package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
)

func TestDaemonCommands(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.sock")
	if runtime.GOOS == "windows" {
		path = fmt.Sprintf(`\\.\pipe\cera-cli-%d-%d`, os.Getpid(), time.Now().UnixNano())
	}
	t.Setenv("CERA_SOCKET", path)
	for _, cmd := range []string{"status", "stop"} {
		if err := cmdDaemon([]string{cmd}); err != nil {
			t.Fatalf("absent: %v", err)
		}
	}
	l, err := api.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := api.NewServer()
	hello := func(version int) api.Handler {
		return func(context.Context, *api.Conn, json.RawMessage) (any, error) {
			return api.HelloResult{Version: version}, nil
		}
	}
	s.Handle("hello", hello(99))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go s.Serve(ctx, l)
	for _, cmd := range []string{"status", "stop"} {
		if err := cmdDaemon([]string{cmd}); err == nil || !strings.Contains(err.Error(), "v99") {
			t.Fatalf("version: %v", err)
		}
	}
	s.Handle("hello", hello(api.Version))
	s.Handle("daemon.stop", func(context.Context, *api.Conn, json.RawMessage) (any, error) { return true, nil })
	start := time.Now()
	if err := cmdDaemon([]string{"stop"}); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) < 5*time.Second {
		t.Fatalf("stop timeout: %v after %v", err, time.Since(start))
	}
	sent := make(chan struct{})
	s.Handle("daemon.stop", func(context.Context, *api.Conn, json.RawMessage) (any, error) {
		return api.AfterReply(true, func() { close(sent) }), nil
	})
	result := make(chan error, 1)
	go func() { result <- cmdDaemon([]string{"stop"}) }()
	select {
	case <-sent:
	case <-time.After(3 * time.Second):
		t.Fatal("no stop reply")
	}
	select {
	case err := <-result:
		t.Fatalf("early return: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("did not observe disconnect")
	}
}
