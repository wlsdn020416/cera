package gitx

import (
	"errors"
	"slices"
	"testing"
)

func TestLandFastForwardInCheckedOutMain(t *testing.T) {
	ctx := t.Context()
	r := newRepo(t)
	run := addTree(t, r, "cera/run-1")
	head := commitFile(t, run, "a.txt", "a\n", "작업")
	if b, err := r.CurrentBranch(ctx); err != nil || b != "main" {
		t.Fatalf("CurrentBranch = %q %v", b, err)
	}
	p, err := r.PlanLand(ctx, "main", "cera/run-1")
	if err != nil || !p.FastForward || p.Already || len(p.Conflicts) > 0 || p.CheckedOutAt == "" || len(p.Dirty) > 0 {
		t.Fatalf("plan = %+v %v", p, err)
	}
	// 주 폴더에 추적 파일 변경이 있으면 거부한다.
	writeFile(t, r.Root, "src/기본.txt", "changed\n")
	if _, err := r.Land(ctx, "main", "cera/run-1", "합치기"); !errors.Is(err, ErrLandDirty) {
		t.Fatalf("dirty Land: %v", err)
	}
	mustGit(t, r.Root, "checkout", "--", "src/기본.txt")
	got, err := r.Land(ctx, "main", "cera/run-1", "합치기")
	if err != nil || !got.FastForward || got.Commit != head || mustGit(t, r.Root, "rev-parse", "HEAD") != head {
		t.Fatalf("Land = %+v %v", got, err)
	}
	if again, err := r.Land(ctx, "main", "cera/run-1", "합치기"); err != nil || !again.Already {
		t.Fatalf("again = %+v %v", again, err)
	}
	if err := r.RemoveWorktree(ctx, run, false); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteMergedBranch(ctx, "cera/run-1", "main"); err != nil {
		t.Fatal(err)
	}
}

func TestLandMergeCommitAndConflict(t *testing.T) {
	ctx := t.Context()
	r := newRepo(t)
	run := addTree(t, r, "cera/run-2")
	commitFile(t, run, "b.txt", "b\n", "작업 b")
	commitFile(t, r.Root, "c.txt", "c\n", "main에서 따로")
	p, err := r.PlanLand(ctx, "main", "cera/run-2")
	if err != nil || p.FastForward || p.Already || len(p.Conflicts) > 0 {
		t.Fatalf("plan = %+v %v", p, err)
	}
	got, err := r.Land(ctx, "main", "cera/run-2", "cera: 실행 #2")
	if err != nil || got.FastForward || got.Commit == "" {
		t.Fatalf("Land = %+v %v", got, err)
	}
	if s := mustGit(t, r.Root, "log", "-1", "--format=%s"); s != "cera: 실행 #2" {
		t.Fatalf("subject = %q", s)
	}

	// 충돌: 같은 파일을 양쪽에서 다르게 고침 → 아무것도 바뀌지 않는다.
	run3 := addTree(t, r, "cera/run-3")
	commitFile(t, run3, "c.txt", "run\n", "작업 c")
	before := commitFile(t, r.Root, "c.txt", "main\n", "main c")
	p, err = r.PlanLand(ctx, "main", "cera/run-3")
	if err != nil || !slices.Equal(p.Conflicts, []string{"c.txt"}) {
		t.Fatalf("conflict plan = %+v %v", p, err)
	}
	if _, err := r.Land(ctx, "main", "cera/run-3", "x"); !errors.Is(err, ErrLandConflict) {
		t.Fatalf("conflict Land: %v", err)
	}
	if mustGit(t, r.Root, "rev-parse", "HEAD") != before || mustGit(t, r.Root, "status", "--porcelain", "--untracked-files=no") != "" {
		t.Fatal("conflict changed main")
	}
	if err := r.DeleteMergedBranch(ctx, "cera/run-3", "main"); err == nil {
		t.Fatal("unmerged branch deleted")
	}
}

func TestLandWhenTargetNotCheckedOut(t *testing.T) {
	ctx := t.Context()
	r := newRepo(t)
	mustGit(t, r.Root, "branch", "release")
	mustGit(t, r.Root, "checkout", "-q", "-b", "other")
	run := addTree(t, r, "cera/run-4")
	commitFile(t, run, "d.txt", "d\n", "작업 d")
	// release를 앞서게 해서 병합 커밋이 필요하게 한다(작업 폴더 없이 만든다).
	mustGit(t, r.Root, "checkout", "-q", "release")
	commitFile(t, r.Root, "e.txt", "e\n", "release e")
	mustGit(t, r.Root, "checkout", "-q", "other")
	p, err := r.PlanLand(ctx, "release", "cera/run-4")
	if err != nil || p.CheckedOutAt != "" || p.FastForward {
		t.Fatalf("plan = %+v %v", p, err)
	}
	got, err := r.Land(ctx, "release", "cera/run-4", "cera: release")
	if err != nil || got.Commit == "" || mustGit(t, r.Root, "rev-parse", "release") != got.Commit {
		t.Fatalf("Land = %+v %v", got, err)
	}
	if parents := mustGit(t, r.Root, "log", "-1", "--format=%P", "release"); len(parents) < 81 {
		t.Fatalf("want merge commit, parents %q", parents)
	}
	if mustGit(t, r.Root, "branch", "--show-current") != "other" {
		t.Fatal("checkout changed")
	}
}
