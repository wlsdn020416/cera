package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func testPath(t *testing.T) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\cera-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	}
	// t.TempDir()은 macOS에서 유닉스 소켓 경로 제한(104바이트)을 넘을 수 있다.
	dir, err := os.MkdirTemp("/tmp", "cera-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "cera.sock")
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

func startServer(t *testing.T, s *Server) (string, context.CancelFunc, <-chan error) {
	t.Helper()
	path := testPath(t)
	l, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, l) }()
	return path, cancel, done
}

func TestRawRequests(t *testing.T) {
	s := NewServer()
	s.Handle("test", func(context.Context, *Conn, json.RawMessage) (any, error) { return true, nil })
	path, _, _ := startServer(t, s)
	c, err := DialConn(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	sc := bufio.NewScanner(c)
	for _, tc := range []struct {
		line, id string
		code     int
	}{
		{`{`, "null", -32700},
		{`[]`, "null", -32600},
		{`{"jsonrpc":"1.0","id":3,"method":"test"}`, "null", -32600},
		{`{"jsonrpc":"2.0","id":true,"method":"test"}`, "null", -32600},
		{`{"jsonrpc":"2.0","id":"abc","method":"test"}`, `"abc"`, 0},
		{`{"jsonrpc":"2.0","id":null,"method":"test"}`, "null", 0},
		{`{"jsonrpc":"2.0","id":1234567890123456789012345,"method":"test"}`, "1234567890123456789012345", 0},
	} {
		fmt.Fprintln(c, tc.line)
		if !sc.Scan() {
			t.Fatalf("%s: %v", tc.line, sc.Err())
		}
		var reply message
		if err := json.Unmarshal(sc.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		code := 0
		if reply.Error != nil {
			code = reply.Error.Code
		}
		if code != tc.code || string(reply.ID) != tc.id || reply.JSONRPC != "2.0" {
			t.Fatalf("%s => %s", tc.line, sc.Text())
		}
	}
}

func TestServeCancelsConnectionsAndLimitsHandlers(t *testing.T) {
	s := NewServer()
	started := make(chan struct{}, maxConcurrentRequests+1)
	finished := make(chan struct{}, maxConcurrentRequests+1)
	s.Handle("wait", func(ctx context.Context, _ *Conn, _ json.RawMessage) (any, error) {
		started <- struct{}{}
		<-ctx.Done()
		finished <- struct{}{}
		return nil, ctx.Err()
	})
	path, cancel, done := startServer(t, s)
	c, err := DialConn(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	for i := range maxConcurrentRequests + 1 {
		fmt.Fprintf(c, "{\"jsonrpc\":\"2.0\",\"id\":%d,\"method\":\"wait\"}\n", i)
	}
	for range maxConcurrentRequests {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("handlers blocked")
		}
	}
	select {
	case <-started:
		t.Fatal("too many handlers")
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("serve did not return")
	}
	if len(finished) != maxConcurrentRequests || len(s.conns) != 0 {
		t.Fatal("handlers or connections left")
	}
	if _, err := io.Copy(io.Discard, c); err != nil && !errors.Is(err, net.ErrClosed) {
		t.Fatal("still open")
	}
}

func TestWriteCancellationAndFailure(t *testing.T) {
	for _, fail := range []bool{true, false} {
		nc, peer := net.Pipe()
		if fail {
			peer.Close()
		}
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		c := &Client{nc: nc, writes: make(chan struct{}, 1), pending: map[uint64]chan message{}}
		if err := c.Call(ctx, "test", nil, nil); err == nil || len(c.pending) != 0 {
			t.Fatalf("write: %v pending %v", err, c.pending)
		}
		cancel()
		if err := nc.SetWriteDeadline(time.Now()); err == nil {
			t.Fatal("failed connection left open")
		}
		peer.Close()
	}
}

func TestConnectDoesNotLaunchOnHandshakeError(t *testing.T) {
	s := NewServer()
	s.Handle("hello", func(context.Context, *Conn, json.RawMessage) (any, error) { return HelloResult{Version: 999}, nil })
	path, _, _ := startServer(t, s)
	t.Setenv("CERA_SOCKET", path)
	_, err := Connect(t.Context(), "", t.TempDir())
	if err == nil || errors.Is(err, ErrNotRunning) || !strings.Contains(err.Error(), "v999") {
		t.Fatalf("version: %v", err)
	}
	s.Handle("hello", func(context.Context, *Conn, json.RawMessage) (any, error) { return nil, Errorf("denied", "denied") })
	if _, err := Connect(t.Context(), "", t.TempDir()); !IsKind(err, "denied") {
		t.Fatalf("handshake: %v", err)
	}
}

func TestLocalNoticeOverflow(t *testing.T) {
	nc, peer := net.Pipe()
	c := &Client{nc: nc, notices: make(chan Notice, 3), done: make(chan struct{})}
	go c.readLoop()
	for range 10 {
		fmt.Fprintln(peer, `{"jsonrpc":"2.0","method":"event","params":{}}`)
	}
	peer.Close()
	<-c.Done()
	if len(c.notices) != 3 {
		t.Fatal(len(c.notices))
	}
	<-c.notices
	<-c.notices
	if n := <-c.notices; string(n.Params) != `{"type":"missed"}` {
		t.Fatalf("last notice %s", n.Params)
	}
}

func TestServerWriteDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		nc, peer := net.Pipe()
		defer peer.Close()
		c := &Conn{nc: nc, writes: make(chan struct{}, 1), done: make(chan struct{})}
		start := time.Now()
		if err := c.Notify("event", true); err == nil || time.Since(start) != 5*time.Second {
			t.Fatalf("deadline: %v after %v", err, time.Since(start))
		}
		select {
		case <-c.Done():
		default:
			t.Fatal("failed write left connection open")
		}
	})
}
