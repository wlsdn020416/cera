package gitx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func (r *Repo) worktreePath(path string) string {
	if !filepath.IsAbs(path) {
		return filepath.Join(r.Root, path)
	}
	return filepath.Clean(path)
}

// linkedWorktree는 등록된 추가 작업 폴더만 찾는다. 경로 별칭과 Windows의
// 대소문자 차이를 처리하고, 하위 폴더가 상위 저장소로 인식되는 것을 막는다.
func (r *Repo) linkedWorktree(ctx context.Context, path string) (ref string, found bool, err error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	root, err := os.Stat(r.Root)
	if err != nil {
		return "", false, err
	}
	if os.SameFile(root, info) {
		return "", false, ErrWorktreeMismatch
	}
	list, err := git(ctx, r.Root, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", false, err
	}
	for i, record := range strings.Split(list, "\x00\x00") {
		name, fields, ok := strings.Cut(record, "\x00")
		if !ok {
			continue
		}
		dir, err := os.Stat(strings.TrimPrefix(name, "worktree "))
		if err != nil || !os.SameFile(info, dir) {
			continue
		}
		// 첫 항목은 주 작업 폴더다. .git이 없어진 경우에도 상위 폴더로
		// 올라가서 명령을 실행하지 않는다.
		if dot, err := os.Stat(filepath.Join(path, ".git")); i == 0 || err != nil || !dot.Mode().IsRegular() {
			return "", false, ErrWorktreeMismatch
		}
		for field := range strings.SplitSeq(fields, "\x00") {
			if branch, ok := strings.CutPrefix(field, "branch "); ok {
				return branch, true, nil
			}
		}
		return "", true, nil // detached HEAD
	}
	return "", false, nil
}

func (r *Repo) EnsureWorktree(ctx context.Context, path, branch string) error {
	path = r.worktreePath(path)
	ref, found, err := r.linkedWorktree(ctx, path)
	if err != nil {
		return err
	}
	if found {
		if ref != "refs/heads/"+branch {
			return ErrWorktreeMismatch
		}
		return nil
	}
	_, err = git(ctx, r.Root, "worktree", "add", "--", path, branch)
	return err
}

func (r *Repo) RemoveWorktree(ctx context.Context, path string, force bool) error {
	path = r.worktreePath(path)
	_, found, err := r.linkedWorktree(ctx, path)
	if err != nil {
		return err
	}
	if found {
		args := []string{"worktree", "remove"}
		if force {
			args = append(args, "--force")
		} else {
			files, err := r.Dirty(ctx, path)
			if err != nil {
				return err
			}
			if len(files) > 0 {
				return ErrDirty
			}
		}
		if _, err := git(ctx, r.Root, append(args, "--", path)...); err != nil {
			return err
		}
	}
	_, err = git(ctx, r.Root, "worktree", "prune")
	return err
}

func (r *Repo) Dirty(ctx context.Context, path string) ([]string, error) {
	out, err := git(ctx, r.worktreePath(path), "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames")
	if err != nil {
		return nil, err
	}
	var files []string
	for entry := range strings.SplitSeq(out, "\x00") {
		if len(entry) > 3 {
			files = append(files, entry[3:]) // XY와 공백 제외
		}
	}
	return files, nil
}

// CheckWorktree는 작업자가 브랜치를 계속 수정하더라도 보고된 커밋만 검사하게 한다.
func (r *Repo) CheckWorktree(ctx context.Context, path, sha string) error {
	_, err := git(ctx, r.Root, "worktree", "add", "--detach", "--", path, sha)
	return err
}
