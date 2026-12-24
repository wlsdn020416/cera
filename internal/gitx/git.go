package gitx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var (
	ErrNotRepo          = errors.New("gitx: not a git repository")
	ErrDirty            = errors.New("gitx: worktree has uncommitted changes")
	ErrWorktreeMismatch = errors.New("gitx: worktree mismatch")
)

type Repo struct{ Root string }

func run(ctx context.Context, dir string, stdout io.Writer, args ...string) error {
	options := []string{"-c", "core.quotepath=false"}
	if args[0] == "merge" {
		// 검사 직후 .git이 사라져도 merge와 --abort가 상위 저장소를 찾지 않게 한다.
		options = append(options, "--git-dir=.git", "--work-tree=.")
	}
	cmd := exec.CommandContext(ctx, "git", append(options, args...)...)
	cmd.WaitDelay = 2 * time.Second
	hideWindow(cmd)
	cmd.Dir = dir
	// 상위 프로세스의 저장소 설정이 작업 폴더 선택을 덮어쓰지 않게 한다.
	for _, env := range cmd.Environ() {
		key, _, _ := strings.Cut(env, "=")
		switch strings.ToUpper(key) {
		case "GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE":
			continue
		}
		cmd.Env = append(cmd.Env, env)
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	var stderr strings.Builder
	cmd.Stdout, cmd.Stderr = stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	var out strings.Builder
	err := run(ctx, dir, &out, args...)
	return out.String(), err
}

func exitCodeIs(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}

func Open(ctx context.Context, dir string) (*Repo, error) {
	root, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		if strings.Contains(err.Error(), "not a git repository") || strings.Contains(err.Error(), "must be run in a work tree") {
			return nil, ErrNotRepo
		}
		return nil, err
	}
	return &Repo{Root: filepath.Clean(strings.TrimRight(root, "\r\n"))}, nil
}

func (r *Repo) Head(ctx context.Context, ref string) (string, error) {
	sha, err := git(ctx, r.Root, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	return strings.TrimSpace(sha), err
}

func (r *Repo) EnsureBranch(ctx context.Context, name, from string) error {
	_, err := git(ctx, r.Root, "show-ref", "--verify", "--quiet", "refs/heads/"+name)
	if !exitCodeIs(err, 1) {
		return err
	}
	_, err = git(ctx, r.Root, "branch", "--", name, from)
	return err
}
