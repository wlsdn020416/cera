package store

import (
	"context"
	"testing"
)

func TestUsageUpsertAndCost(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	up := func(u UsageRow) bool {
		ch, err := s.UpsertUsage(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		return ch
	}
	w := UsageRow{RunID: 1, TaskID: 7, Role: "worker", Source: "worker:7:codex:a", Model: "m", Input: 10, CacheRead: 90, Output: 5, Measured: true}
	if !up(w) {
		t.Fatal("first insert must report change")
	}
	if up(w) {
		t.Fatal("same values must not report change")
	}
	w.Output = 8
	if !up(w) {
		t.Fatal("new values must report change")
	}
	up(UsageRow{RunID: 1, Role: "judge.plan", Source: "judgment:1", Input: 3, Output: 2, Measured: true})
	up(UsageRow{RunID: 2, Role: "judge.review", Source: "judgment:2", Input: 100, Measured: true})
	up(UsageRow{RunID: 1, Role: "judge.review", Source: "judgment:3", Input: 999, Measured: false})
	c, err := s.CostOf(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if c.Honey.Total != 108 || c.Wax.Total != 5 || c.ByTask[7].Total != 108 || c.Wax.Calls != 1 {
		t.Fatalf("cost = %+v", c)
	}
	all, _ := s.CostOf(ctx, 0)
	if all.Wax.Total != 105 {
		t.Fatalf("project wax = %+v", all.Wax)
	}
}

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestClaimPlanJudgment(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	dir := t.TempDir()
	if err := s.SaveJudgment(ctx, dir, Judgment{Kind: "plan", InputHash: "h1", Model: "m", Input: 7, Measured: true}, []byte("in"), []byte("{}"), []byte("raw")); err != nil {
		t.Fatal(err)
	}
	if err := s.ClaimPlanJudgment(ctx, 5, 0); err != nil {
		t.Fatal(err)
	}
	c, _ := s.CostOf(ctx, 5)
	if c.Wax.Total != 7 || c.Wax.Calls != 1 {
		t.Fatalf("run cost after claim = %+v", c.Wax)
	}
	if err := s.ClaimPlanJudgment(ctx, 6, 0); err != nil { // 이미 붙은 판단은 다시 붙지 않는다
		t.Fatal(err)
	}
	if c, _ := s.CostOf(ctx, 6); c.Wax.Calls != 0 {
		t.Fatalf("claimed twice: %+v", c.Wax)
	}
}
