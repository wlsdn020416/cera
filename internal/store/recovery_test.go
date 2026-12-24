package store

import (
	"errors"
	"testing"
)

func TestAtomicTaskRecords(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, tasks, err := s.CreateRun(ctx, "g", "", "", []NewTask{{Title: "one", Spec: "body"}}, func(int64) string { return "spec" })
	if err != nil {
		t.Fatal(err)
	}
	id := tasks[0].ID
	report := Report{TaskID: id, Status: "done", Commit: "abc"}
	c := Change{From: []string{"planned"}, To: "reported", Data: make(chan int)}
	if _, err := s.ApplyReport(ctx, report, c); err == nil {
		t.Fatal("expected event marshal error")
	}
	c.Data = nil
	report.Attempt = 1
	if _, err := s.ApplyReport(ctx, report, c); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	if rows, err := s.Reports(ctx, id); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	report.Attempt = 0
	for _, want := range []bool{true, false} {
		if got, err := s.ApplyReport(ctx, report, c); got != want || err != nil {
			t.Fatal(got, err)
		}
	}
	m := &Message{ID: "intent", Text: "request"}
	c = Change{From: []string{"reported"}, To: "working", Message: m, Data: make(chan int)}
	if _, err := s.UpdateTask(ctx, id, c); err == nil {
		t.Fatal("expected rollback")
	}
	if rows, err := s.Messages(ctx, id); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	c.Data = nil
	if _, err := s.UpdateTask(ctx, id, c); err != nil {
		t.Fatal(err)
	}
	if rows, err := s.Messages(ctx, id); err != nil || len(rows) != 1 || rows[0].Delivered != "pending" {
		t.Fatal(rows, err)
	}
	for _, want := range []bool{true, false} {
		if got, err := s.ClaimMessage(ctx, m.ID); got != want || err != nil {
			t.Fatal(got, err)
		}
	}
}

func TestRejectCyclicPlan(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, _, err = s.CreateRun(t.Context(), "g", "", "", []NewTask{{DependsOn: []int{2}}, {DependsOn: []int{1}}}, nil)
	if err == nil {
		t.Fatal("cycle accepted")
	}
	if runs, err := s.Runs(t.Context()); err != nil || len(runs) > 0 {
		t.Fatal(runs, err)
	}
}
