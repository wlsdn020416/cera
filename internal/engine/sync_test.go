package engine

import (
	"context"
	"io"
	"log"
	"strings"
	"testing"

	"github.com/wlsdn020416/cera/internal/store"
)

// syncGit은 받아오기·합치기를 흉내 낸다.
type syncGit struct {
	*fakeGit
	conflicts []string
	resolving bool
	landed    bool
}

func (g *syncGit) CurrentBranch(context.Context) (string, error) { return "main", nil }
func (g *syncGit) PlanLand(context.Context, string, string) (LandCheck, error) {
	c := LandCheck{TargetSHA: "m", BranchSHA: "r"}
	if !g.resolving && g.conflicts != nil {
		c.Conflicts = []string{"index.html"}
	} else {
		c.FastForward = true
	}
	return c, nil
}
func (g *syncGit) Land(context.Context, string, string, string) (LandOutcome, error) {
	g.landed = true
	return LandOutcome{Commit: "r", FastForward: true}, nil
}
func (g *syncGit) DeleteMergedBranch(context.Context, string, string) error { return nil }
func (g *syncGit) CommitSubjects(context.Context, string, string) ([]CommitInfo, error) {
	return nil, nil
}
func (g *syncGit) StartMerge(context.Context, string, string, string) (SyncOutcome, error) {
	if len(g.conflicts) > 0 {
		g.resolving = true
		return SyncOutcome{Conflicts: g.conflicts}, nil
	}
	return SyncOutcome{Commit: "s"}, nil
}
func (g *syncGit) MergeInProgress(context.Context, string) bool { return g.resolving }
func (g *syncGit) AbortMerge(context.Context, string) error     { g.resolving = false; return nil }

func TestSyncRunConflictBlocksLandUntilResolved(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(root + "/.cera")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	g := &syncGit{fakeGit: newFakeGit(), conflicts: []string{"index.html"}}
	e := New(DefaultConfig(root, "cera"), st, g, &fakeJudge{plan: PlanDraft{Summary: "s", Tasks: []store.NewTask{{Title: "a", Spec: "a"}}}}, &fakeRT{}, log.New(io.Discard, "", 0), nil)
	ctx := context.Background()
	run, _, err := e.CreatePlan(ctx, "목표")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.SyncRun(ctx, run.ID); err == nil {
		t.Fatal("sync allowed before the run is done")
	}
	if err := st.SetRun(ctx, run.ID, []string{"draft"}, "done", map[string]any{"branch": "cera/run-1", "base_branch": "main"}, nil); err != nil {
		t.Fatal(err)
	}
	r, err := e.SyncRun(ctx, run.ID)
	if err != nil || len(r.Conflicts) != 1 || r.Target != "main" || r.Branch != "cera/run-1" {
		t.Fatalf("sync = %+v %v", r, err)
	}
	if p := ResolvePrompt(r, "ko"); !strings.Contains(p, "index.html") || strings.ContainsAny(p, "\r\n") {
		t.Fatalf("prompt = %q", p)
	}
	if p := ResolvePrompt(r, "en"); !strings.Contains(p, "index.html") || !strings.Contains(p, "Respond in English") || strings.ContainsAny(p, "\r\n") {
		t.Fatalf("prompt = %q", p)
	}
	p, err := e.LandPreview(ctx, run.ID)
	if err != nil || !p.Resolving || p.Blocked == "" {
		t.Fatalf("preview while resolving = %+v %v", p, err)
	}
	if _, err := e.Land(ctx, run.ID, false); err == nil || g.landed {
		t.Fatal("landed while resolving")
	}
	if _, err := e.SyncRun(ctx, run.ID); err == nil {
		t.Fatal("second sync while resolving")
	}
	// 작업자가 커밋해 병합이 끝났다.
	g.resolving, g.conflicts = false, []string{}
	g.conflicts = nil
	if p, err := e.LandPreview(ctx, run.ID); err != nil || p.Blocked != "" || !p.FastForward {
		t.Fatalf("preview after resolve = %+v %v", p, err)
	}
	if _, err := e.Land(ctx, run.ID, false); err != nil || !g.landed {
		t.Fatalf("land: %v", err)
	}
	if _, err := e.SyncRun(ctx, run.ID); err == nil {
		t.Fatal("sync allowed after landing")
	}
}
