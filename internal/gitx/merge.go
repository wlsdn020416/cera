package gitx

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"
)

type MergeResult struct {
	Commit                  string
	Conflict, AlreadyMerged bool
	Files                   []string
}

func (r *Repo) Merge(ctx context.Context, worktree, branch, message string) (MergeResult, error) {
	return r.MergeInto(ctx, worktree, "", branch, message)
}

// MergeInto는 병합 직전 실행 worktree가 여전히 target 브랜치인지 확인한다.
func (r *Repo) MergeInto(ctx context.Context, worktree, target, branch, message string) (MergeResult, error) {
	dir := r.worktreePath(worktree)
	ref, found, err := r.linkedWorktree(ctx, dir)
	if err != nil {
		return MergeResult{}, err
	}
	if !found || (target != "" && ref != "refs/heads/"+target) {
		return MergeResult{}, ErrWorktreeMismatch
	}
	// 기존에 진행 중인 병합을 이번 호출의 충돌로 보고 중단하지 않는다.
	state, err := git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-path", "MERGE_HEAD")
	if err != nil {
		return MergeResult{}, err
	}
	state = strings.TrimRight(state, "\r\n")
	if _, err := os.Stat(state); err == nil {
		return MergeResult{}, errors.New("gitx: merge already in progress")
	} else if !errors.Is(err, os.ErrNotExist) {
		return MergeResult{}, err
	}

	// 이미 포함된 커밋이면 작성자 설정이나 병합 커밋이 필요 없다.
	_, err = git(ctx, dir, "merge-base", "--is-ancestor", "--", branch, "HEAD")
	if err == nil {
		return MergeResult{AlreadyMerged: true}, nil
	}
	if !exitCodeIs(err, 1) {
		return MergeResult{}, err
	}
	if target != "" {
		current, err := git(ctx, dir, "symbolic-ref", "--quiet", "HEAD")
		if err != nil || strings.TrimSpace(current) != ref {
			return MergeResult{}, errors.Join(ErrWorktreeMismatch, err)
		}
	}
	_, mergeErr := git(ctx, dir, "merge", "--no-ff", "-m", message, "--", branch)
	if mergeErr == nil {
		target := Repo{Root: dir}
		sha, err := target.Head(ctx, "HEAD")
		return MergeResult{Commit: sha}, err
	}
	if _, err := os.Stat(state); err != nil {
		return MergeResult{}, mergeErr
	}

	// 호출이 취소됐어도 시작한 병합을 정리할 시간은 제한적으로 보장한다.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	out, listErr := git(cleanup, dir, "diff", "--name-only", "--diff-filter=U", "-z")
	_, abortErr := git(cleanup, dir, "merge", "--abort")
	if listErr != nil || abortErr != nil || out == "" || ctx.Err() != nil {
		return MergeResult{}, errors.Join(mergeErr, listErr, abortErr, ctx.Err())
	}
	return MergeResult{Conflict: true, Files: nulList(out)}, nil
}
