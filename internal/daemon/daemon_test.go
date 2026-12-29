package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/hc"
)

func socketPath(t *testing.T) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\cera-daemon-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	}
	// t.TempDir()은 macOS에서 유닉스 소켓 경로 제한(104바이트)을 넘을 수 있다.
	dir, err := os.MkdirTemp("/tmp", "cera-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "c.sock")
}

func testDaemon(t *testing.T) *Daemon {
	d := New(Config{Home: t.TempDir(), Socket: socketPath(t), HC: hc.Options{HcPath: filepath.Join(t.TempDir(), "no-hc")}})
	t.Cleanup(func() {
		for _, s := range d.projects {
			if s != nil {
				s.Close()
			}
		}
	})
	return d
}

func TestRestoreAndRegister(t *testing.T) {
	d := testDaemon(t)
	root := t.TempDir()
	other := t.TempDir()
	missing := filepath.Join(root, "offline")
	for _, p := range []string{root, other} {
		if err := os.Mkdir(filepath.Join(p, ".cera"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := json.Marshal([]string{root, missing, other})
	if err := os.WriteFile(d.projectsFile(), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := d.loadProjects(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(d.projectsFile()); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("restored %s: %v", got, err)
	}
	if d.projects[root] == nil || d.projects[other] == nil || len(d.projects) != 3 {
		t.Fatal(d.projects)
	}
	p := t.TempDir()
	if _, err := d.openProject(p, true); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(d.projectsFile())
	var paths []string
	if err != nil || json.Unmarshal(got, &paths) != nil || len(paths) != 4 || !slices.Contains(paths, missing) || !slices.Contains(paths, p) {
		t.Fatalf("saved %s: %v", got, err)
	}
	if _, err := d.openProject(missing, false); err == nil {
		t.Fatal("missing project opened")
	}
	if err := os.Mkdir(missing, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := d.openProject(missing, true); err != nil || d.projects[missing] == nil {
		t.Fatalf("retry: %v", err)
	}
}

func TestRegistrationFailure(t *testing.T) {
	d := testDaemon(t)
	if err := os.Mkdir(d.projectsFile(), 0700); err != nil {
		t.Fatal(err)
	}
	p := t.TempDir()
	if _, err := d.openProject(p, true); err == nil || len(d.projects) != 0 {
		t.Fatalf("failed save: %v, %v", err, d.projects)
	}
	if files, err := os.ReadDir(d.cfg.Home); err != nil || len(files) != 1 {
		t.Fatalf("temporary files %v, %v", files, err)
	}
}

func TestCachedInit(t *testing.T) {
	d := testDaemon(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".cera"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := d.openProject(root, false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".gitignore")
	if err := os.Mkdir(path, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := d.openProject(root, true); err == nil {
		t.Fatal("ignored .gitignore error")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("bin"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := d.openProject(root, true); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "bin\n.cera/\n" {
		t.Fatalf(".gitignore %q: %v", b, err)
	}
}

func TestListenerReleasedAfterSetupError(t *testing.T) {
	d := testDaemon(t)
	d.cfg.Home = filepath.Join(d.cfg.Home, "file")
	if err := os.WriteFile(d.cfg.Home, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := d.Run(t.Context()); err == nil {
		t.Fatal("bad home accepted")
	}
	l, err := api.Listen(d.cfg.Socket)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
}

func TestSameProject(t *testing.T) {
	if sameProject("/work/Foo", "/work/foo") != (runtime.GOOS == "windows") || !sameProject("/work/Foo/", "/work/Foo") {
		t.Fatal("path comparison")
	}
}

func TestHCTimeouts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		_, _, err := subscribeHC(t.Context(), func(ctx context.Context, _ map[string]any) (*hc.Events, hc.Snapshot, error) {
			<-ctx.Done()
			return nil, hc.Snapshot{}, ctx.Err()
		}, 15*time.Second)
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 15*time.Second {
			t.Fatal(err)
		}
		d := New(Config{})
		start = time.Now()
		next := func(ctx context.Context) (hc.Notice, error) {
			select {
			case <-ctx.Done():
				return hc.Notice{}, ctx.Err()
			case <-time.After(10 * time.Second):
				if time.Since(start) == 20*time.Second {
					return hc.Notice{Heartbeat: 0}, nil
				}
				return hc.Notice{Event: &hc.Event{}}, nil
			}
		}
		err = d.readHC(t.Context(), nil, next, 45*time.Second)
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 65*time.Second {
			t.Fatalf("heartbeat %s: %v", time.Since(start), err)
		}
	})
}

func terminal(addr, project string) hc.Terminal {
	return hc.Terminal{Address: addr, Labels: map[string]string{"cera.project": project}}
}

func TestSubscriberOverflowIsLocal(t *testing.T) {
	d := testDaemon(t)
	slow := &subscription{events: make(chan liveEvent, 3)}
	fast := &subscription{events: make(chan liveEvent, 20)}
	d.subs[&api.Conn{}] = slow
	d.subs[&api.Conn{}] = fast
	for range 10 {
		d.resetTerms([]hc.Terminal{terminal("a", "A")})
	}
	if len(fast.events) != 10 || len(slow.events) != 3 {
		t.Fatal("wrong event counts")
	}
	for range 2 {
		if e := <-slow.events; e.Type != "terminal" {
			t.Fatal(e)
		}
	}
	if b, _ := json.Marshal(<-slow.events); string(b) != `{"type":"missed"}` {
		t.Fatalf("overflow %s", b)
	}
}

func TestSubscribeFilterSnapshotAndStop(t *testing.T) {
	d := testDaemon(t)
	d.resetTerms([]hc.Terminal{terminal("a", "A"), terminal("b", "B")})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	serverCtx, stop := context.WithCancel(ctx)
	defer stop()
	d.stop = stop
	l, err := api.Listen(d.cfg.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := api.NewServer()
	d.routes(s)
	done := make(chan error, 1)
	go func() { done <- s.Serve(serverCtx, l) }()
	c, err := api.Dial(ctx, d.cfg.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var snap hc.Snapshot
	if err := c.Call(ctx, "events.subscribe", map[string]string{"project": "A"}, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Terminals) != 1 || snap.Terminals[0].Address != "a" || snap.Seq != 2 {
		t.Fatalf("%+v", snap)
	}
	d.resetTerms([]hc.Terminal{terminal("a", "A")})
	d.setHC(nil, errors.New("offline"))
	d.resetTerms([]hc.Terminal{terminal("b", "B")})
	for _, want := range []string{"terminal", "terminal_removed"} {
		select {
		case n := <-c.Notices():
			var e liveEvent
			if json.Unmarshal(n.Params, &e) != nil || e.Type != want || e.Type == "terminal_removed" && e.Address != "a" {
				t.Fatalf("want %s, got %s", want, n.Params)
			}
		case <-ctx.Done():
			t.Fatal("missing " + want)
		}
	}
	if err := c.Call(ctx, "daemon.stop", nil, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stop failed")
	}
	select {
	case <-c.Done():
	case <-time.After(time.Second):
		t.Fatal("connection open")
	}
}
