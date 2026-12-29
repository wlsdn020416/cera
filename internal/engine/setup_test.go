package engine

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPrepareWorktree(t *testing.T) {
	root, wt := t.TempDir(), t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(root, "web", "node_modules", "pkg"), 0755))
	must(os.WriteFile(filepath.Join(root, "web", "node_modules", "pkg", "index.js"), []byte("x"), 0644))
	must(os.WriteFile(filepath.Join(root, "local.env"), []byte("A=1"), 0644))

	cfg := DefaultConfig(root, "")
	cfg.Worktree = WorktreeSetup{Links: []string{"web/node_modules", "local.env"}, Run: []string{"generate"}}
	e := New(cfg, nil, nil, nil, nil, log.New(io.Discard, "", 0), nil)
	var ran []string
	e.runChecks = func(_ context.Context, dir, line string, _ time.Duration) (string, bool, error) {
		ran = append(ran, dir+"|"+line)
		return "", true, nil
	}
	ctx := context.Background()
	must(e.prepareWorktree(ctx, wt))
	if b, err := os.ReadFile(filepath.Join(wt, "web", "node_modules", "pkg", "index.js")); err != nil || string(b) != "x" {
		t.Fatalf("linked folder: %q %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(wt, "local.env")); err != nil || string(b) != "A=1" {
		t.Fatalf("copied file: %q %v", b, err)
	}
	if len(ran) != 1 || ran[0] != wt+"|generate" {
		t.Fatalf("run = %v", ran)
	}
	// 같은 worktree에 같은 설정이면 다시 하지 않는다.
	must(e.prepareWorktree(ctx, wt))
	if len(ran) != 1 {
		t.Fatalf("ran twice: %v", ran)
	}

	// 지우기 전에 연결만 뗀다: 원본은 그대로, 복사한 파일은 남는다.
	e.unlinkWorktree(wt)
	if _, err := os.Lstat(filepath.Join(wt, "web", "node_modules")); !os.IsNotExist(err) {
		t.Fatalf("link still there: %v", err)
	}
	must(os.RemoveAll(wt))
	if _, err := os.Stat(filepath.Join(root, "web", "node_modules", "pkg", "index.js")); err != nil {
		t.Fatalf("original removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "local.env")); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareWorktreeErrors(t *testing.T) {
	for _, bad := range []string{"../x", "/abs", "C:/x", `d:\x`, "d:relative", ".git/hooks", ".cera", "."} {
		if _, err := cleanLink(bad); err == nil {
			t.Errorf("cleanLink(%q) accepted", bad)
		}
	}
	root, wt := t.TempDir(), t.TempDir()
	cfg := DefaultConfig(root, "")
	cfg.Worktree = WorktreeSetup{Links: []string{"missing"}}
	e := New(cfg, nil, nil, nil, nil, log.New(io.Discard, "", 0), nil)
	if err := e.prepareWorktree(context.Background(), wt); err == nil || !strings.Contains(err.Error(), "원본에 없습니다") {
		t.Fatalf("missing source: %v", err)
	}
	cfg.Worktree = WorktreeSetup{Run: []string{"boom"}}
	e = New(cfg, nil, nil, nil, nil, log.New(io.Discard, "", 0), nil)
	e.runChecks = func(context.Context, string, string, time.Duration) (string, bool, error) {
		return "no wails", false, nil
	}
	err := e.prepareWorktree(context.Background(), wt)
	if err == nil || !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "no wails") {
		t.Fatalf("failed command: %v", err)
	}
	// 실패한 준비는 기억하지 않는다(다음 배정 때 다시 한다).
	if e.prepared[wt] != "" {
		t.Fatal("failed setup remembered")
	}
}
