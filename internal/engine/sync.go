package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// 대상 브랜치가 실행 중에 바뀌어 합칠 때 충돌하면, 그 브랜치의 최신 내용을 실행 브랜치로 받아온다.
// 충돌이 나면 실행 worktree에 병합을 진행 중으로 남겨 두고(데몬이 해결 작업자를 띄운다), 작업자가 커밋하면
// 실행 브랜치가 대상 브랜치를 포함하게 되어 앞으로 감기로 합칠 수 있다. 대상 브랜치는 건드리지 않는다.

// Syncer는 받아오기를 지원하는 Git 어댑터다.
type Syncer interface {
	StartMerge(ctx context.Context, dir, from, message string) (SyncOutcome, error)
	MergeInProgress(ctx context.Context, dir string) bool
	AbortMerge(ctx context.Context, dir string) error
}

// SyncOutcome은 Git이 받아온 결과다.
type SyncOutcome struct {
	Commit    string
	Already   bool
	Conflicts []string
}

// SyncResult는 SyncRun 결과다.
type SyncResult struct {
	Run       int64
	Target    string
	Branch    string
	Worktree  string
	Commit    string
	Already   bool
	Conflicts []string
}

func (e *Engine) syncer() (Syncer, error) {
	s, ok := e.git.(Syncer)
	if !ok {
		return nil, errors.New("this git backend cannot merge the target branch into a run")
	}
	return s, nil
}

// Resolving은 실행 worktree에 충돌 해결 중인 병합이 있는지다.
func (e *Engine) Resolving(ctx context.Context, runID int64) bool {
	s, err := e.syncer()
	return err == nil && s.MergeInProgress(ctx, e.runWorktree(runID))
}

// SyncRun은 대상 브랜치의 최신 내용을 실행 브랜치(실행 worktree)로 받아온다.
func (e *Engine) SyncRun(ctx context.Context, runID int64) (SyncResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.syncer()
	if err != nil {
		return SyncResult{}, err
	}
	l, err := e.lander()
	if err != nil {
		return SyncResult{}, err
	}
	run, err := e.st.Run(ctx, runID)
	if err != nil {
		return SyncResult{}, err
	}
	out := SyncResult{Run: runID, Branch: run.Branch, Worktree: e.runWorktree(runID), Conflicts: []string{}}
	switch {
	case run.State != "done":
		return out, ErrLandState
	case run.LandedCommit != "":
		return out, fmt.Errorf("run %d is already merged into %s", runID, run.LandedInto)
	}
	if out.Branch == "" {
		out.Branch = runBranch(runID)
	}
	if out.Target, err = landTarget(ctx, l, run.BaseBranch); err != nil {
		return out, err
	}
	if err := e.checkTarget(ctx, out.Target); err != nil {
		return out, err
	}
	if err := e.git.EnsureWorktree(ctx, out.Worktree, out.Branch); err != nil {
		return out, err
	}
	if s.MergeInProgress(ctx, out.Worktree) {
		return out, errors.New("이미 충돌을 푸는 중입니다. 해결 작업자가 끝내거나 병합을 취소한 뒤 다시 시도하세요")
	}
	if dirty, err := e.git.Dirty(ctx, out.Worktree); err != nil {
		return out, err
	} else if len(dirty) > 0 {
		return out, fmt.Errorf("실행 worktree에 커밋하지 않은 변경이 있습니다: %s", strings.Join(head(dirty, 5), ", "))
	}
	if err := e.prepareWorktree(ctx, out.Worktree); err != nil {
		return out, err
	}
	m, err := s.StartMerge(ctx, out.Worktree, out.Target, fmt.Sprintf("cera: 실행 #%d에 %s 최신 내용 받아오기", runID, out.Target))
	if err != nil {
		return out, err
	}
	out.Commit, out.Already = m.Commit, m.Already
	out.Conflicts = append(out.Conflicts, m.Conflicts...)
	e.notify()
	return out, nil
}

// AbortSync는 실행 worktree에서 진행 중인 받아오기 병합을 취소한다.
func (e *Engine) AbortSync(ctx context.Context, runID int64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.syncer()
	if err != nil {
		return err
	}
	if err := s.AbortMerge(ctx, e.runWorktree(runID)); err != nil {
		return err
	}
	e.notify()
	return nil
}

// ResolvePrompt는 충돌 해결 작업자에게 줄 첫 지시(한 줄)다.
func ResolvePrompt(r SyncResult, lang string) string {
	files := strings.Join(head(r.Conflicts, 20), ", ")
	if lang == "en" {
		return fmt.Sprintf("[cera] Run #%d has conflicts while merging %s into %s in this directory. Conflicting files include %s. "+
			"Resolve the conflict markers while preserving the intent of both sides. Build and test the project, then run git add and git commit --no-edit to finish the merge. "+
			"Do not switch branches or push. If you cannot resolve a conflict, leave the merge in progress, explain why and stop. Respond in English.",
			r.Run, r.Target, r.Branch, files)
	}
	return fmt.Sprintf("[cera 충돌 해결] 실행 #%d 브랜치 %s 에 %s 의 최신 내용을 받아오다 충돌이 났고, 이 폴더에서 병합이 진행 중입니다. 충돌 파일: %s. "+
		"양쪽 변경의 의도를 모두 살려 충돌 표시(<<<<<<< ======= >>>>>>>)를 풀고, 프로젝트의 빌드·테스트로 확인한 뒤 git add 하고 git commit --no-edit 로 병합을 마치세요. "+
		"%s 등 다른 브랜치로 바꾸거나 push 하지 마세요. 풀 수 없으면 병합을 취소하지 말고 이유를 말한 뒤 멈추세요.",
		r.Run, r.Branch, r.Target, files, r.Target)
}
