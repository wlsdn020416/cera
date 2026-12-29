package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wlsdn020416/cera/internal/agents"
	"github.com/wlsdn020416/cera/internal/store"
)

type screenRT struct {
	*fakeRT
	text    string
	stopErr error
}

func (r *screenRT) Tail(context.Context, string, int) (string, error) { return r.text, nil }
func (r *screenRT) Stop(ctx context.Context, addr string) error {
	if r.stopErr != nil {
		return r.stopErr
	}
	return r.fakeRT.Stop(ctx, addr)
}

func limitHarness(t *testing.T, auto bool) (*harness, *screenRT, int64) {
	h := newHarness(t, []store.NewTask{{Title: "API", Agent: "codex", Spec: "edit"}})
	rt := &screenRT{fakeRT: h.rt, text: "You've hit your limit · resets 8pm"}
	h.e.rt = rt
	h.e.cfg.AgentSettings = func() agents.Settings { s := agents.Defaults(); s.Worker = "claude"; s.AutoSwitch = auto; return s }
	run, tasks, err := h.e.CreatePlan(h.ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if tasks[0].Agent != "claude" {
		t.Fatal("worker override ignored")
	}
	h.e.AcceptPlan(h.ctx, run.ID)
	if _, err = h.e.StartRun(h.ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	h.step()
	return h, rt, tasks[0].ID
}

func workerError(h *harness, id int64) {
	row := h.want(id, StDispatched)
	w, err := h.rt.Get(h.ctx, row.Terminal)
	if err != nil || w == nil {
		h.t.Fatal("missing worker")
	}
	w.Status = "error"
	h.e.OnWorker(h.ctx, *w)
}

func TestLimitSwitchPreservesEdits(t *testing.T) {
	h, rt, id := limitHarness(t, false)
	workerError(h, id)
	h.step()
	old := h.want(id, StLimited)
	if err := os.MkdirAll(old.Worktree, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(old.Worktree, "unsaved")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	rt.stopErr = errors.New("cannot stop")
	if _, err := h.e.SwitchAgent(h.ctx, id, 0, "codex"); err == nil {
		t.Fatal("old writer still live")
	}
	h.want(id, StLimited)
	rt.stopErr = nil
	if _, err := h.e.SwitchAgent(h.ctx, id, 0, "codex"); err != nil {
		t.Fatal(err)
	}
	h.step()
	next := h.want(id, StDispatched)
	if next.Worktree != old.Worktree || next.Branch != old.Branch || next.Agent != "codex" || next.Tries() != 0 || next.Attempt != 1 || next.SessionID != "" {
		t.Fatalf("%+v", next)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatal("lost edits")
	}
	argv := rt.started[1].Argv
	if argv[0] != "codex" || argv[1] == "resume" || !strings.Contains(argv[len(argv)-1], "git diff --cached") {
		t.Fatal(argv)
	}
	attempt := 0
	if _, err := h.e.Report(h.ctx, ReportInput{Task: id, Attempt: &attempt, Status: "failed", Summary: "old worker"}); err != nil {
		t.Fatal(err)
	}
	h.want(id, StDispatched)
	if _, err := h.e.SwitchAgent(h.ctx, id, 0, "codex"); err == nil {
		t.Fatal("accepted stale request")
	}
}

func TestOneAutomaticSwitch(t *testing.T) {
	h, rt, id := limitHarness(t, true)
	workerError(h, id)
	h.step()
	h.step()
	if h.want(id, StDispatched).Agent != "codex" {
		t.Fatal("no switch")
	}
	rt.text = "You've hit your usage limit. Try again tomorrow."
	workerError(h, id)
	h.step()
	h.step()
	h.want(id, StLimited)
	if len(rt.started) != 2 {
		t.Fatal("bounce")
	}
	if _, err := h.e.Retry(h.ctx, id, "again"); err != nil {
		t.Fatal(err)
	}
	h.step()
	if _, err := h.e.Retry(h.ctx, id, "again"); err != nil {
		t.Fatal(err)
	}
	if h.want(id, StDispatched).Agent != "codex" {
		t.Fatal("wrong provider")
	}
}

func TestLimitNotGenericFailure(t *testing.T) {
	for _, line := range []string{"HTTP 429: rate limit exceeded", "Login required", "Network error", "5시간 잔여: 1%", "❯ You've hit your limit"} {
		h, rt, id := limitHarness(t, true)
		rt.text = line
		workerError(h, id)
		h.step()
		h.want(id, StFailed)
	}
}
