package engine

import (
	"context"
	"testing"

	"github.com/wlsdn020416/cera/internal/store"
)

type passingReview struct{ *fakeJudge }

func (j passingReview) Review(context.Context, int64, []ReviewItem) (ReviewResult, error) {
	return ReviewResult{Verdict: "pass"}, nil
}

type clippedGit struct{ *fakeGit }

func (g clippedGit) Diff(context.Context, string, string, int) (string, bool, error) {
	return "+part", true, nil
}

func TestCheckedMerge(t *testing.T) {
	for _, tc := range []struct{ name, check, changed, want string }{
		{"clean", "node --test", "order.js", StMerging},
		{"truncated", "node --test", "order.js", StWaitingUser},
		{"disabled", "node --test", "order.js", StWaitingUser},
		{"noCheck", "", "order.js", StWaitingUser},
		{"scope", "node --test", "else.js", StWaitingUser},
		{"concerns", "node --test", "order.js", StWaitingUser},
		{"moved", "node --test", "order.js", StWaitingUser},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, []store.NewTask{{Title: "price", Spec: "sum", Agent: "claude", Scope: []string{"order.js"}, Check: tc.check}})
			h.e.cfg.AutoMergeChecked = tc.name != "disabled"
			if tc.name == "truncated" {
				h.e.git = clippedGit{h.git}
			}
			if tc.name != "concerns" {
				h.e.judge = passingReview{h.j}
			}
			r, tasks, err := h.e.CreatePlan(h.ctx, "coffee")
			if err != nil {
				t.Fatal(err)
			}
			h.e.AcceptPlan(h.ctx, r.ID)
			if _, err := h.e.StartRun(h.ctx, r.ID); err != nil {
				t.Fatal(err)
			}
			h.step()
			id := tasks[0].ID
			branch := h.state(id).Branch
			h.git.commits[branch] = []string{"c1"}
			h.git.changed["c1"] = []string{tc.changed}
			if res := h.report(id, "done"); !res.Accepted {
				t.Fatal(res)
			}
			h.step()
			if tc.name == "moved" {
				h.git.commits[branch] = []string{"c1", "c2"}
			}
			h.step()
			h.want(id, tc.want)
		})
	}
}

func TestRunPolicyAndEditedCheck(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Title: "price", Spec: "sum", Agent: "claude", Scope: []string{"order.js"}, Check: "node --test"}})
	r, tasks, err := h.e.CreatePlan(h.ctx, "coffee")
	if err != nil {
		t.Fatal(err)
	}
	edit := PlanEdit{Op: "update", Task: tasks[0].ID, Check: new("  node --test order.test.js  ")}
	if err := h.e.EditPlan(h.ctx, r.ID, edit); err != nil {
		t.Fatal(err)
	}
	if got := h.state(tasks[0].ID).Check; got != "node --test order.test.js" {
		t.Fatal(got)
	}
	for _, policy := range []bool{true, false} {
		accepted, err := h.e.AcceptWithPolicy(h.ctx, r.ID, policy)
		if err != nil || !accepted.AutoMerge {
			t.Fatalf("policy: %+v %v", accepted, err)
		}
	}
	if err := h.e.EditPlan(h.ctx, r.ID, edit); err == nil {
		t.Fatal("edited accepted plan")
	}
	next, _, err := h.e.CreatePlan(h.ctx, "second")
	if err != nil || next.AutoMerge {
		t.Fatalf("new draft: %+v %v", next, err)
	}
}
