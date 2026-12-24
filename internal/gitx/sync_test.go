package gitx

import (
	"slices"
	"testing"
)

func TestSyncConflictLeavesMergeThenLandFastForwards(t *testing.T) {
	ctx := t.Context()
	r := newRepo(t)
	run := addTree(t, r, "cera/run-1")
	commitFile(t, run, "c.txt", "run\n", "작업 c")
	mainHead := commitFile(t, r.Root, "c.txt", "main\n", "main c")

	got, err := r.StartMerge(ctx, run, "main", "받아오기")
	if err != nil || !slices.Equal(got.Conflicts, []string{"c.txt"}) || !r.MergeInProgress(ctx, run) {
		t.Fatalf("StartMerge = %+v %v", got, err)
	}
	if mustGit(t, r.Root, "rev-parse", "HEAD") != mainHead {
		t.Fatal("sync changed main")
	}
	// 해결 작업자가 하는 일: 풀고 커밋.
	writeFile(t, run, "c.txt", "main+run\n")
	mustGit(t, run, "add", "c.txt")
	mustGit(t, run, "commit", "--no-edit")
	if r.MergeInProgress(ctx, run) {
		t.Fatal("merge still in progress")
	}
	p, err := r.PlanLand(ctx, "main", "cera/run-1")
	if err != nil || !p.FastForward || len(p.Conflicts) > 0 {
		t.Fatalf("plan after resolve = %+v %v", p, err)
	}
	if again, err := r.StartMerge(ctx, run, "main", "x"); err != nil || !again.Already {
		t.Fatalf("again = %+v %v", again, err)
	}
}

func TestSyncCleanAndAbort(t *testing.T) {
	ctx := t.Context()
	r := newRepo(t)
	run := addTree(t, r, "cera/run-2")
	commitFile(t, run, "a.txt", "a\n", "작업 a")
	commitFile(t, r.Root, "b.txt", "b\n", "main b")
	got, err := r.StartMerge(ctx, run, "main", "받아오기")
	if err != nil || got.Commit == "" || len(got.Conflicts) > 0 {
		t.Fatalf("clean = %+v %v", got, err)
	}

	commitFile(t, run, "b.txt", "run\n", "작업 b")
	commitFile(t, r.Root, "b.txt", "main2\n", "main b2")
	before := mustGit(t, run, "rev-parse", "HEAD")
	if got, err := r.StartMerge(ctx, run, "main", "받아오기"); err != nil || len(got.Conflicts) == 0 {
		t.Fatalf("conflict = %+v %v", got, err)
	}
	if _, err := r.StartMerge(ctx, run, "main", "받아오기"); err == nil {
		t.Fatal("second merge allowed while one is in progress")
	}
	if err := r.AbortMerge(ctx, run); err != nil || r.MergeInProgress(ctx, run) || mustGit(t, run, "rev-parse", "HEAD") != before {
		t.Fatalf("abort: %v", err)
	}
}
