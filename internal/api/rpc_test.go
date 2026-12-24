package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func testPath(t *testing.T) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\cera-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	}
	return filepath.Join(t.TempDir(), "cera.sock")
}

func TestServerClientRoundTrip(t *testing.T) {
	path := testPath(t)
	l, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer()
	s.Handle("hello", func(ctx context.Context, c *Conn, p json.RawMessage) (any, error) {
		return HelloResult{Version: Version, DaemonVersion: "test", PID: os.Getpid()}, nil
	})
	s.Handle("echo", func(ctx context.Context, c *Conn, p json.RawMessage) (any, error) {
		var in struct{ Text string }
		json.Unmarshal(p, &in)
		c.Notify("event", map[string]any{"seq": 1, "type": "echoed"})
		return map[string]string{"text": in.Text}, nil
	})
	s.Handle("fail", func(ctx context.Context, c *Conn, p json.RawMessage) (any, error) {
		return nil, Errorf("not_found", "no such task")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go s.Serve(ctx, l)

	c, err := Dial(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var out struct{ Text string }
	if err := c.Call(ctx, "echo", map[string]string{"text": "안녕"}, &out); err != nil || out.Text != "안녕" {
		t.Fatalf("echo = %+v, %v", out, err)
	}
	select {
	case n := <-c.Notices():
		if n.Method != "event" {
			t.Fatalf("notice = %+v", n)
		}
	case <-ctx.Done():
		t.Fatal("no notice")
	}
	if err := c.Call(ctx, "fail", nil, nil); !IsKind(err, "not_found") {
		t.Fatalf("fail err = %v", err)
	}
	if err := c.Call(ctx, "nope", nil, nil); err == nil {
		t.Fatal("want method-not-found error")
	}
}
