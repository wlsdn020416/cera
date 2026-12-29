package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/engine"
	"github.com/wlsdn020416/cera/internal/store"
)

// 실제 RPC와 저장소를 사용하되 작업자를 띄우는 엔진 루프는 돌리지 않는다.
func planClient(t *testing.T) (*api.Client, string, *store.Store, *engine.Engine) {
	t.Helper()
	d := testDaemon(t)
	root, err := d.openProject(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	st := d.projects[root]
	e := engine.New(engine.DefaultConfig(root, "cera"), st, nil, nil, nil, nil, nil)
	d.engines[root] = e
	return daemonClient(t, d), root, st, e
}

func daemonClient(t *testing.T, d *Daemon) *api.Client {
	t.Helper()
	l, err := api.Listen(d.cfg.Socket)
	if err != nil {
		t.Fatal(err)
	}
	s := api.NewServer()
	d.routes(s)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = s.Serve(ctx, l)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	c, err := api.Dial(ctx, d.cfg.Socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestEditPlanRPC(t *testing.T) {
	c, root, st, _ := planClient(t)
	ctx := t.Context()
	path := func(id int64) string { return filepath.Join(st.Dir, "tasks", fmt.Sprintf("%d.md", id)) }
	// 순번과 ID가 다르고 다른 실행이 있는 경우.
	_, other, err := st.CreateRun(ctx, "다른 실행", "", root, []store.NewTask{{Title: "외부"}}, path)
	if err != nil {
		t.Fatal(err)
	}
	r, rows, err := st.CreateRun(ctx, "목표", "", root, []store.NewTask{
		{Title: "제거"},
		{Title: "준비", Spec: "기초", Agent: "claude"},
		{Title: "A", Spec: "내용 A", Agent: "claude", Scope: []string{"a", "b"}, Check: "go test ./a", DependsOn: []int{1, 2}},
		{Title: "B", Spec: "내용 B", Agent: "codex", Scope: []string{"b", "c"}, Check: "go test ./b", DependsOn: []int{3, 5}},
		{Title: "도구"},
		{Title: "마무리", DependsOn: []int{3, 4}},
	}, path)
	if err != nil {
		t.Fatal(err)
	}
	first, prep, a, b, tool, last := rows[0].ID, rows[1].ID, rows[2].ID, rows[3].ID, rows[4].ID, rows[5].ID
	var v RunView
	edit := func(p engine.PlanEdit) error {
		return c.Call(ctx, "plan.edit", map[string]any{"project": root, "run": r.ID, "edit": p}, &v)
	}
	for _, p := range []engine.PlanEdit{
		{Op: "update", Task: a, Size: new("tiny")},
		{Op: "update", Task: a, Agent: new("other")},
		{Op: "update", Task: a, DependsOn: []int64{a}},
		{Op: "update", Task: a, DependsOn: []int64{other[0].ID}},
		{Op: "update", Task: prep, DependsOn: []int64{last}},
		{Op: "merge", Task: a, Other: last}, // A → B → 마무리의 양 끝
		{Op: "merge", Task: a, Other: a},
		{Op: "remove", Task: other[0].ID},
	} {
		if err := edit(p); !api.IsKind(err, "edit_failed") {
			t.Fatalf("accepted %+v: %v", p, err)
		}
	}
	if err := edit(engine.PlanEdit{Op: "remove", Task: first}); err != nil {
		t.Fatal(err)
	}
	if len(v.Tasks) != 5 || v.Tasks[1].Seq != 2 || !slices.Equal(v.Tasks[1].DependsOn, []int64{prep}) {
		t.Fatal(v.Tasks)
	}
	if err := edit(engine.PlanEdit{Op: "update", Task: a, Title: new("새 제목"), Spec: new("새 내용"), Size: new("large"), Agent: new("codex")}); err != nil {
		t.Fatal(err)
	}
	if err := edit(engine.PlanEdit{Op: "update", Task: last, DependsOn: []int64{}}); err != nil || len(v.Tasks[4].DependsOn) != 0 {
		t.Fatalf("clear dependencies: %v %v", v.Tasks, err)
	}
	if err := edit(engine.PlanEdit{Op: "update", Task: last, DependsOn: []int64{b}}); err != nil {
		t.Fatal(err)
	}
	if err := edit(engine.PlanEdit{Op: "merge", Task: a, Other: b}); err != nil {
		t.Fatal(err)
	}
	var runs []RunView
	if err := c.Call(ctx, "run.list", map[string]string{"project": root}, &runs); err != nil {
		t.Fatal(err)
	}
	got := runs[0].Tasks
	if len(got) != 4 || got[3].Seq != 4 || !slices.Equal(got[3].DependsOn, []int64{a}) {
		t.Fatal(got)
	}
	m := got[1]
	if m.ID != a || m.Title != "새 제목 + B" || m.Agent != "codex" || m.Size != "large" ||
		m.SpecBody == nil || *m.SpecBody != "새 내용\n\n내용 B" || m.Check != "(go test ./a) && (go test ./b)" ||
		!slices.Equal(m.Scope, []string{"a", "b", "c"}) || !slices.Equal(m.DependsOn, []int64{prep, tool}) {
		t.Fatalf("merged: %+v", m)
	}
	if data, err := os.ReadFile(path(a)); err != nil || !strings.Contains(string(data), *m.SpecBody) || !strings.Contains(string(data), m.Check) {
		t.Fatalf("spec: %s %v", data, err)
	}
	if err := c.Call(ctx, "plan.accept", map[string]any{"project": root, "run": r.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if err := edit(engine.PlanEdit{Op: "remove", Task: a}); !api.IsKind(err, "edit_failed") {
		t.Fatalf("queued: %v", err)
	}
}

func TestConcurrencyRPC(t *testing.T) {
	c, root, st, e := planClient(t)
	ctx := t.Context()
	params := map[string]any{"project": root}
	var n int
	if err := c.Call(ctx, "concurrency.get", params, &n); err != nil || n != 2 {
		t.Fatalf("default: %d %v", n, err)
	}
	path := filepath.Join(st.Dir, "config.json")
	for _, bad := range []any{-1, 0, 5, 1.5, "2"} {
		params["concurrency"] = bad
		if err := c.Call(ctx, "concurrency.set", params, nil); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) || e.Config().Concurrency != 2 {
		t.Fatal("invalid input changed settings")
	}
	if err := os.WriteFile(path, []byte(`{"max_attempts":7,"extra":{"id":9007199254740993}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{4, 1} {
		params["concurrency"] = want
		if err := c.Call(ctx, "concurrency.set", params, &n); err != nil || n != want || e.Config().Concurrency != want {
			t.Fatalf("set: %d %v", n, err)
		}
		if err := c.Call(ctx, "concurrency.get", params, &n); err != nil || n != want {
			t.Fatalf("get: %d %v", n, err)
		}
		cfg, err := engine.LoadConfig(root, "")
		if err != nil || cfg.Concurrency != want || cfg.MaxAttempts != 7 {
			t.Fatalf("reload: %+v %v", cfg, err)
		}
		if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), "9007199254740993") {
			t.Fatalf("extra: %s %v", data, err)
		}
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	params["concurrency"] = 3
	if err := c.Call(ctx, "concurrency.set", params, nil); err == nil || e.Config().Concurrency != 1 {
		t.Fatalf("bad config: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "{" {
		t.Fatalf("overwrote broken config: %s %v", data, err)
	}
}
