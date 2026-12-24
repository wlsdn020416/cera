package engine

import (
	"os"
	"strings"
	"testing"

	"github.com/wlsdn020416/cera/internal/store"
)

func TestEditPlanAndStart(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Title: "원본", Spec: "이전", Agent: "codex"}})
	r, tasks, err := h.e.CreatePlan(h.ctx, "목표")
	if err != nil {
		t.Fatal(err)
	}
	id := tasks[0].ID
	if err := h.e.EditPlan(h.ctx, r.ID, PlanEdit{Op: "remove", Task: id}); err == nil {
		t.Fatal("removed last task")
	}
	edit := PlanEdit{Op: "update", Task: id, Spec: new("수정")}
	begin := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		<-begin
		result <- h.e.EditPlan(h.ctx, r.ID, edit)
	}()
	close(begin)
	if _, err := h.e.AcceptPlan(h.ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.e.StartRun(h.ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	want := "이전"
	if err := <-result; err == nil {
		want = "수정"
	}
	// 시작했지만 아직 배정 전이라 작업 자체는 여전히 planned다.
	edit.Spec = new("시작 후")
	if err := h.e.EditPlan(h.ctx, r.ID, edit); err == nil {
		t.Fatal("edited running plan")
	}
	row := h.want(id, StPlanned)
	if row.SpecBody == nil || *row.SpecBody != want {
		t.Fatalf("saved spec: %+v", row)
	}
	if data, err := os.ReadFile(row.SpecPath); err != nil || !strings.Contains(string(data), "\n"+want+"\n") {
		t.Fatalf("instruction: %s %v", data, err)
	}
	if _, err := h.e.StopRun(h.ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.e.EditPlan(h.ctx, r.ID, edit); err == nil {
		t.Fatal("edited paused plan")
	}
}

func TestConcurrencyAcrossRuns(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Title: "A", Agent: "codex"}, {Title: "B", Agent: "codex"}})
	first := h.start()
	if len(h.rt.started) != 2 {
		t.Fatal(h.rt.started)
	}
	if err := h.e.SetConcurrency(1); err != nil {
		t.Fatal(err)
	}
	h.start()
	if len(h.rt.started) != 2 || len(h.rt.stopped) != 0 {
		t.Fatal("lowering the limit stopped workers or dispatched extra tasks")
	}
	if _, err := h.e.StopRun(h.ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{3, 4} {
		if err := h.e.SetConcurrency(n); err != nil {
			t.Fatal(err)
		}
		h.step()
		if len(h.rt.started) != n || len(h.rt.stopped) != 0 {
			t.Fatalf("limit %d: started %d stopped %v", n, len(h.rt.started), h.rt.stopped)
		}
	}
}
