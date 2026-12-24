package gitx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(t.Context(), dir, args...)
	if err != nil {
		t.Fatalf("git %q: %v", args, err)
	}
	return strings.TrimSpace(out)
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func commitFile(t *testing.T, dir, name, content, subject string) string {
	t.Helper()
	writeFile(t, dir, name, content)
	mustGit(t, dir, "add", "--", name)
	mustGit(t, dir, "commit", "-m", subject)
	return mustGit(t, dir, "rev-parse", "HEAD")
}

func newRepo(t *testing.T) *Repo {
	t.Helper()
	tmp := t.TempDir()
	writeFile(t, tmp, "global", "")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(tmp, "global"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, key := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		if _, ok := os.LookupEnv(key); ok {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	dir := filepath.Join(tmp, "저장소 root")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "init", "-b", "main")
	mustGit(t, dir, "config", "--local", "user.name", "Test User")
	mustGit(t, dir, "config", "--local", "user.email", "test@example.com")
	commitFile(t, dir, "src/기본.txt", "base\n", "처음")
	r, err := Open(t.Context(), filepath.Join(dir, "src"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.Stat(r.Root)
	if err != nil || !os.SameFile(got, want) {
		t.Fatalf("Root = %q, want %q (%v)", r.Root, dir, err)
	}
	return r
}

func addTree(t *testing.T, r *Repo, branch string) string {
	t.Helper()
	dir := filepath.Join(r.Root, ".cera", "worktrees", branch)
	if err := r.EnsureBranch(t.Context(), branch, "main"); err != nil {
		t.Fatal(err)
	}
	if err := r.EnsureWorktree(t.Context(), dir, branch); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestOpen(t *testing.T) {
	dir := t.TempDir()
	if _, err := Open(t.Context(), dir); !errors.Is(err, ErrNotRepo) {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Open(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("Open canceled: %v", err)
	}
}

func TestWorktree(t *testing.T) {
	ctx := t.Context()
	r := newRepo(t)
	const branch = "cera/t1"
	dir := addTree(t, r, branch)
	sha := commitFile(t, dir, "a.txt", "a", "task")
	if err := r.EnsureBranch(ctx, branch, "main"); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Head(ctx, branch); err != nil || got != sha {
		t.Fatalf("Head = %q, want %q (%v)", got, sha, err)
	}
	if err := r.EnsureWorktree(ctx, dir, branch); err != nil {
		t.Fatal(err)
	}
	if err := r.EnsureWorktree(ctx, dir, "main"); !errors.Is(err, ErrWorktreeMismatch) {
		t.Fatalf("mismatch: %v", err)
	}
	writeFile(t, dir, "a.txt", "staged")
	mustGit(t, dir, "add", "a.txt")
	writeFile(t, dir, "src/기본.txt", "modified")
	writeFile(t, dir, "new/새 파일.txt", "untracked")
	files, err := r.Dirty(ctx, dir)
	slices.Sort(files)
	if err != nil || !slices.Equal(files, []string{"a.txt", "new/새 파일.txt", "src/기본.txt"}) {
		t.Fatalf("Dirty = %q (%v)", files, err)
	}
	if err := r.RemoveWorktree(ctx, dir, false); !errors.Is(err, ErrDirty) {
		t.Fatalf("dirty remove: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := r.RemoveWorktree(ctx, dir, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed worktree: %v", err)
	}
	if err := r.RemoveWorktree(ctx, dir, false); err != nil {
		t.Fatal(err)
	}
	if err := r.EnsureWorktree(ctx, dir, branch); err != nil {
		t.Fatal(err)
	}
	if err := r.RemoveWorktree(ctx, dir, false); err != nil {
		t.Fatal(err)
	}
}

func TestPruneWorktree(t *testing.T) {
	r := newRepo(t)
	stale := addTree(t, r, "stale")
	dir := addTree(t, r, "task")
	if err := os.Remove(filepath.Join(stale, ".git")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Merge(t.Context(), stale, "task", "unsafe"); !errors.Is(err, ErrWorktreeMismatch) {
		t.Fatalf("Merge with missing .git: %v", err)
	}
	if err := r.RemoveWorktree(t.Context(), dir, false); err != nil {
		t.Fatal(err)
	}
	if list := mustGit(t, r.Root, "worktree", "list", "--porcelain"); strings.Contains(list, "refs/heads/stale") {
		t.Fatalf("stale worktree after prune: %s", list)
	}
}

func TestDiff(t *testing.T) {
	ctx := t.Context()
	r := newRepo(t)
	dir := addTree(t, r, "task")
	first := commitFile(t, dir, "src/한 글.txt", "내용\n", "첫 번째")
	second := commitFile(t, dir, "src/한 글.txt", "변경\n", "두 번째")
	commitFile(t, r.Root, "base-only.txt", "base\n", "base moved")
	commits, err := r.Commits(ctx, "main", "task")
	if err != nil || !slices.Equal(commits, []Commit{{first, "첫 번째"}, {second, "두 번째"}}) {
		t.Fatalf("Commits = %+v (%v)", commits, err)
	}
	files, err := r.ChangedFiles(ctx, "main", "task")
	if err != nil || !slices.Equal(files, []string{"src/한 글.txt"}) {
		t.Fatalf("ChangedFiles = %q (%v)", files, err)
	}
	stat, err := r.DiffStat(ctx, "main", "task")
	if err != nil || !strings.Contains(stat, "src/한 글.txt") || !strings.Contains(stat, "1 file changed") {
		t.Fatalf("DiffStat = %q (%v)", stat, err)
	}
	diff, cut, err := r.Diff(ctx, "main", "task", 4096)
	if err != nil || cut || !strings.Contains(diff, "+변경") || strings.Contains(diff, "base-only") {
		t.Fatalf("Diff = %q, %v (%v)", diff, cut, err)
	}
	for _, limit := range []int{0, 10, strings.Index(diff, "변경") + 1, len(diff)} {
		got, cut, err := r.Diff(ctx, "main", "task", limit)
		want := strings.ToValidUTF8(diff[:limit], "")
		if err != nil || cut != (limit < len(diff)) || got != want || !utf8.ValidString(got) {
			t.Fatalf("Diff(%d) = %q, %v (%v), want %q", limit, got, cut, err, want)
		}
	}
}

func TestOutOfScope(t *testing.T) {
	for _, tc := range []struct {
		files, globs, want []string
	}{
		{[]string{"a.go"}, nil, nil},
		{[]string{"README.md", "sub/a.md", "b.MD"}, []string{"*.md"}, []string{"sub/a.md", "b.MD"}},
		{[]string{"src/login/a/b.go", "src/login/a", "src/Login/a", "src/logins/a"}, []string{"src/login/**"}, []string{"src/Login/a", "src/logins/a"}},
		{[]string{"app/frontend/src/a.ts", "app/frontend/src/a/b.ts", "a.md"}, []string{"app/frontend/src/*.ts", "*.md"}, []string{"app/frontend/src/a/b.ts"}},
		{[]string{"한.go", "src/가.go", "src/a/b.go", "aa.go"}, []string{"**/?.go"}, []string{"aa.go"}},
		{[]string{"a/b/c", "a/x/b/y/b/z/c", "a/c"}, []string{"a/**/b/**/c"}, []string{"a/c"}},
		{[]string{"a/b", "c"}, []string{"**"}, nil},
	} {
		if got := OutOfScope(tc.files, tc.globs); !slices.Equal(got, tc.want) || tc.want == nil && got != nil {
			t.Errorf("OutOfScope(%q, %q) = %q, want %q", tc.files, tc.globs, got, tc.want)
		}
	}
}

func TestPinnedWorktreeAndMergeTarget(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	run, task := addTree(t, r, "run"), addTree(t, r, "task")
	mustGit(t, task, "mv", "src/기본.txt", "allowed.txt")
	mustGit(t, task, "commit", "-m", "move")
	sha := mustGit(t, task, "rev-parse", "HEAD")
	files, err := r.ChangedFiles(ctx, "run", sha)
	if err != nil || !slices.Equal(OutOfScope(files, []string{"allowed.txt"}), []string{"src/기본.txt"}) {
		t.Fatal(files, err)
	}
	commitFile(t, task, "extra.txt", "unreviewed", "extra")
	check := t.TempDir()
	if err := r.CheckWorktree(ctx, check, sha); err != nil {
		t.Fatal(err)
	}
	if got := mustGit(t, check, "rev-parse", "HEAD"); got != sha {
		t.Fatal(got)
	}
	if err := r.RemoveWorktree(ctx, check, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.MergeInto(ctx, run, "wrong", sha, "unsafe"); !errors.Is(err, ErrWorktreeMismatch) {
		t.Fatal(err)
	}
	if got := mustGit(t, run, "rev-parse", "HEAD"); got != mustGit(t, r.Root, "rev-parse", "HEAD") {
		t.Fatal("wrong branch changed")
	}
	if _, err := r.MergeInto(ctx, run, "run", sha, "safe"); err != nil {
		t.Fatal(err)
	}
	if got := mustGit(t, run, "rev-parse", "HEAD^2"); got != sha {
		t.Fatal(got)
	}
}
