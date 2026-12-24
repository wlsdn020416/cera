package gitx

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMerge(t *testing.T) {
	ctx := t.Context()
	r := newRepo(t)
	runDir := addTree(t, r, "run")
	task := addTree(t, r, "task")
	base := mustGit(t, r.Root, "rev-parse", "HEAD")
	head := commitFile(t, task, "한 글.txt", "추가\n", "task")
	for _, dir := range []string{r.Root, filepath.Join(r.Root, "src"), filepath.Join(r.Root, ".cera")} {
		if _, err := r.Merge(ctx, dir, "task", "unsafe"); !errors.Is(err, ErrWorktreeMismatch) {
			t.Fatalf("Merge(%q): %v", dir, err)
		}
	}
	// 상위 프로세스가 주 작업 폴더를 가리켜도 지정한 worktree에서만 병합한다.
	t.Setenv("GIT_DIR", filepath.Join(r.Root, ".git"))
	t.Setenv("GIT_WORK_TREE", r.Root)
	got, err := r.Merge(ctx, runDir, "task", "작업 병합")
	if err != nil || got.Conflict || got.AlreadyMerged || got.Commit != mustGit(t, runDir, "rev-parse", "HEAD") {
		t.Fatalf("Merge = %+v (%v)", got, err)
	}
	log := mustGit(t, runDir, "log", "-1", "--format=%P|%s|%an <%ae>|%cn <%ce>")
	if want := base + " " + head + "|작업 병합|Test User <test@example.com>|Test User <test@example.com>"; log != want {
		t.Fatalf("merge commit = %q, want %q", log, want)
	}
	again, err := r.Merge(ctx, runDir, "task", "다시")
	if err != nil || !again.AlreadyMerged || again.Conflict || mustGit(t, runDir, "rev-parse", "HEAD") != got.Commit {
		t.Fatalf("repeat Merge = %+v (%v)", again, err)
	}
	if mustGit(t, r.Root, "rev-parse", "HEAD") != base || mustGit(t, r.Root, "branch", "--show-current") != "main" {
		t.Fatal("main worktree changed")
	}
}

func TestMergeConflict(t *testing.T) {
	ctx := t.Context()
	r := newRepo(t)
	runDir := addTree(t, r, "run")
	task := addTree(t, r, "task")
	const file = "src/기본.txt"
	before := commitFile(t, runDir, file, "ours\n", "run")
	commitFile(t, task, file, "theirs\n", "task")
	got, err := r.Merge(ctx, runDir, "task", "conflict")
	if err != nil || !got.Conflict || got.AlreadyMerged || got.Commit != "" || !slices.Equal(got.Files, []string{file}) {
		t.Fatalf("Merge = %+v (%v)", got, err)
	}
	if files, err := r.Dirty(ctx, runDir); err != nil || len(files) != 0 {
		t.Fatalf("Dirty after conflict = %q (%v)", files, err)
	}
	if mustGit(t, runDir, "rev-parse", "HEAD") != before {
		t.Fatal("HEAD moved after conflict")
	}
	if _, err := git(ctx, runDir, "rev-parse", "--verify", "MERGE_HEAD"); err == nil {
		t.Fatal("MERGE_HEAD still exists")
	}
}

func TestMergeMissingIdentity(t *testing.T) {
	r := newRepo(t)
	runDir := addTree(t, r, "run")
	task := addTree(t, r, "task")
	commitFile(t, task, "new.txt", "task", "task")
	mustGit(t, r.Root, "config", "--local", "user.useConfigOnly", "true")
	mustGit(t, r.Root, "config", "--local", "--unset", "user.name")
	mustGit(t, r.Root, "config", "--local", "--unset", "user.email")
	if got, err := r.Merge(t.Context(), runDir, "main", "already"); err != nil || !got.AlreadyMerged {
		t.Fatalf("already merged without identity: %+v (%v)", got, err)
	}
	got, err := r.Merge(t.Context(), runDir, "task", "merge")
	if err == nil || got.Conflict || !strings.Contains(err.Error(), "user.email") || !strings.Contains(err.Error(), "user.name") {
		t.Fatalf("missing identity: %+v (%v)", got, err)
	}
}
