package gitx

import (
	"context"
	"errors"
	"os"
	"strings"
)

// 대상 브랜치(보통 main)의 최신 내용을 실행 worktree로 받아오기. 충돌이 나면 병합을 진행 중으로 남겨 둔다
// (해결 작업자가 그 폴더에서 풀고 커밋한다). 대상 브랜치는 건드리지 않는다.

// SyncResult는 받아오기 결과다.
type SyncResult struct {
	Commit    string   // 충돌 없이 합쳤으면 새 커밋
	Already   bool     // 이미 최신
	Conflicts []string // 충돌 파일(병합은 진행 중으로 남음)
}

// StartMerge는 dir(실행 worktree)에서 from 브랜치를 병합한다. 충돌이면 중단하지 않는다.
func (r *Repo) StartMerge(ctx context.Context, dir, from, message string) (SyncResult, error) {
	if r.MergeInProgress(ctx, dir) {
		return SyncResult{}, errors.New("gitx: merge already in progress")
	}
	if _, err := git(ctx, dir, "merge-base", "--is-ancestor", "refs/heads/"+from, "HEAD"); err == nil {
		return SyncResult{Already: true}, nil
	} else if !exitCodeIs(err, 1) {
		return SyncResult{}, err
	}
	_, mergeErr := git(ctx, dir, "merge", "--no-ff", "-m", message, "refs/heads/"+from)
	if mergeErr == nil {
		sha, err := (&Repo{Root: dir}).Head(ctx, "HEAD")
		return SyncResult{Commit: sha}, err
	}
	if !r.MergeInProgress(ctx, dir) {
		return SyncResult{}, mergeErr
	}
	out, err := git(ctx, dir, "diff", "--name-only", "--diff-filter=U", "-z")
	if err != nil {
		return SyncResult{}, errors.Join(mergeErr, err)
	}
	files := nulList(out)
	if len(files) == 0 {
		files = []string{"(알 수 없는 충돌)"}
	}
	return SyncResult{Conflicts: files}, nil
}

// MergeInProgress는 dir에서 병합이 진행 중인지다.
func (r *Repo) MergeInProgress(ctx context.Context, dir string) bool {
	state, err := git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-path", "MERGE_HEAD")
	if err != nil {
		return false
	}
	_, err = os.Stat(strings.TrimSpace(state))
	return err == nil
}

// AbortMerge는 dir에서 진행 중인 병합을 취소한다.
func (r *Repo) AbortMerge(ctx context.Context, dir string) error {
	if !r.MergeInProgress(ctx, dir) {
		return nil
	}
	_, err := git(ctx, dir, "merge", "--abort")
	return err
}
