package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/hc"
)

func TestProjectRemove(t *testing.T) {
	d := testDaemon(t)
	p, busy := t.TempDir(), t.TempDir()
	for _, dir := range []string{p, busy} {
		if _, err := d.openProject(dir, true); err != nil {
			t.Fatal(err)
		}
	}
	busyAbs := d.projectPath(busy)
	w := terminal("w", busyAbs)
	w.State = "live"
	d.resetTerms([]hc.Terminal{w})

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	serverCtx, stop := context.WithCancel(ctx)
	defer stop()
	l, err := api.Listen(d.cfg.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := api.NewServer()
	d.routes(s)
	go func() { _ = s.Serve(serverCtx, l) }()
	c, err := api.Dial(ctx, d.cfg.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	// 살아 있는 터미널이 있으면 거부한다.
	if err := c.Call(ctx, "project.remove", map[string]string{"path": busy}, nil); err == nil {
		t.Fatal("removed a project with a live terminal")
	}
	if err := c.Call(ctx, "project.remove", map[string]string{"path": p}, nil); err != nil {
		t.Fatal(err)
	}
	var list []string
	if err := c.Call(ctx, "project.list", nil, &list); err != nil || len(list) != 1 || list[0] != busyAbs {
		t.Fatalf("list = %v %v", list, err)
	}
	// 폴더와 .cera 기록은 남는다.
	if _, err := os.Stat(filepath.Join(p, ".cera")); err != nil {
		t.Fatal(".cera removed")
	}
	if err := c.Call(ctx, "project.remove", map[string]string{"path": p}, nil); err == nil {
		t.Fatal("second remove should fail")
	}
}
