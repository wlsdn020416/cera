package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/wlsdn020416/cera/internal/store"
)

// 실행 결과를 대상 브랜치(고른 브랜치, 고르지 않았으면 실행을 시작한 브랜치)에 합치기.
// 사람이 누를 때만 한다(엔진이 스스로 하지 않는다).

var (
	ErrLandConflict = errors.New("merging into the target branch would conflict")
	ErrLandDirty    = errors.New("the target branch's folder has uncommitted changes")
	ErrLandState    = errors.New("run is not done")
)

// Lander는 합치기를 지원하는 Git 어댑터다. 데몬의 gitAdapter가 구현한다.
type Lander interface {
	CurrentBranch(ctx context.Context) (string, error)
	PlanLand(ctx context.Context, target, branch string) (LandCheck, error)
	Land(ctx context.Context, target, branch, message string) (LandOutcome, error)
	DeleteMergedBranch(ctx context.Context, name, into string) error
	CommitSubjects(ctx context.Context, base, branch string) ([]CommitInfo, error) // 오래된 것부터
}

// LandCheck는 Git이 본 합치기 가능 여부다.
type LandCheck struct {
	TargetSHA, BranchSHA string
	Already, FastForward bool
	Conflicts            []string
	CheckedOutAt         string
	Dirty                []string
}

// LandOutcome은 Git이 합친 결과다.
type LandOutcome struct {
	Commit               string
	FastForward, Already bool
}

// CommitInfo는 커밋 한 개다.
type CommitInfo struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
}

// LandPreview는 합치기 전에 보여 줄 정보다. Blocked가 비면 합칠 수 있다.
type LandPreview struct {
	Run           int64
	Target        string
	Branch        string
	Commits       []CommitInfo // 최신순
	Stat          string
	Files         []string
	Already       bool
	FastForward   bool
	ConflictFiles []string
	Dirty         []string
	CheckedOutAt  string
	Resolving     bool // 실행 worktree에서 받아온 병합의 충돌을 푸는 중
	Worktree      string
	Blocked       string
	targetGone    bool
}

// LandDone은 합친 결과다.
type LandDone struct {
	Run         int64
	Target      string
	Commit      string
	FastForward bool
	Already     bool
	Cleaned     []string
}

func (e *Engine) lander() (Lander, error) {
	l, ok := e.git.(Lander)
	if !ok {
		return nil, errors.New("this git backend cannot merge into the target branch")
	}
	return l, nil
}

// landTarget은 합칠 대상 브랜치다: 고르거나 실행을 시작한 브랜치, 기록이 없으면(예전 실행) 지금 체크아웃된 브랜치.
func landTarget(ctx context.Context, l Lander, baseBranch string) (string, error) {
	if baseBranch != "" {
		return baseBranch, nil
	}
	b, err := l.CurrentBranch(ctx)
	if err != nil {
		return "", err
	}
	if b == "" {
		return "", errors.New("합칠 브랜치를 알 수 없습니다: 프로젝트 폴더가 브랜치에 있지 않습니다(분리된 HEAD)")
	}
	return b, nil
}

// LandPreview는 실행을 합치기 전에 점검한다. 아무것도 바꾸지 않는다.
func (e *Engine) LandPreview(ctx context.Context, runID int64) (LandPreview, error) {
	l, err := e.lander()
	if err != nil {
		return LandPreview{}, err
	}
	run, err := e.st.Run(ctx, runID)
	if err != nil {
		return LandPreview{}, err
	}
	p := LandPreview{Run: runID, Branch: run.Branch, Worktree: e.runWorktree(runID), Commits: []CommitInfo{}, Files: []string{}, ConflictFiles: []string{}, Dirty: []string{}}
	p.Resolving = e.Resolving(ctx, runID)
	if p.Branch == "" {
		p.Branch = runBranch(runID)
	}
	if p.Target, err = landTarget(ctx, l, run.BaseBranch); err != nil {
		p.Blocked = err.Error()
		return p, nil
	}
	if run.State != "done" {
		p.Blocked = "실행이 아직 끝나지 않았습니다. 모든 작업이 병합된 뒤 합칠 수 있습니다."
		if run.Branch == "" {
			return p, nil
		}
	}
	if err := e.checkTarget(ctx, p.Target); err != nil {
		p.Blocked, p.targetGone = err.Error(), true
		return p, nil
	}
	c, err := l.PlanLand(ctx, p.Target, p.Branch)
	if err != nil {
		return p, err
	}
	p.Already, p.FastForward, p.CheckedOutAt = c.Already, c.FastForward, c.CheckedOutAt
	p.ConflictFiles = append(p.ConflictFiles, c.Conflicts...)
	p.Dirty = append(p.Dirty, c.Dirty...)
	if !c.Already {
		commits, err := l.CommitSubjects(ctx, c.TargetSHA, c.BranchSHA)
		if err != nil {
			return p, err
		}
		slices.Reverse(commits)
		p.Commits = append(p.Commits, commits...)
		if p.Stat, err = e.git.DiffStat(ctx, c.TargetSHA, c.BranchSHA); err != nil {
			return p, err
		}
		files, err := e.git.ChangedFiles(ctx, c.TargetSHA, c.BranchSHA)
		if err != nil {
			return p, err
		}
		p.Files = append(p.Files, files...)
	}
	switch {
	case p.Blocked != "":
	case p.Resolving:
		p.Blocked = fmt.Sprintf("%s 최신 내용을 받아와 충돌을 푸는 중입니다. 해결 작업자가 병합을 커밋하면 합칠 수 있습니다.", p.Target)
	case len(p.ConflictFiles) > 0:
		p.Blocked = fmt.Sprintf("%s 브랜치와 충돌하는 파일이 있어 합칠 수 없습니다. %s에서 먼저 충돌을 풀어 주세요.", p.Target, p.Branch)
	case len(p.Dirty) > 0:
		p.Blocked = fmt.Sprintf("%s 에 커밋하지 않은 변경이 있습니다. 커밋하거나 되돌린 뒤 다시 시도하세요.", p.CheckedOutAt)
	}
	return p, nil
}

// Land는 실행 브랜치를 대상 브랜치에 합친다. cleanup이면 실행 worktree와 합쳐진 cera 브랜치를 지운다.
func (e *Engine) Land(ctx context.Context, runID int64, cleanup bool) (LandDone, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	l, err := e.lander()
	if err != nil {
		return LandDone{}, err
	}
	p, err := e.LandPreview(ctx, runID)
	if err != nil {
		return LandDone{}, err
	}
	run, err := e.st.Run(ctx, runID)
	if err != nil {
		return LandDone{}, err
	}
	done := LandDone{Run: runID, Target: p.Target, Cleaned: []string{}}
	switch {
	case run.State != "done":
		return done, ErrLandState
	case p.Target == "", p.targetGone:
		return done, errors.New(p.Blocked)
	case p.Resolving:
		return done, errors.New(p.Blocked)
	case len(p.ConflictFiles) > 0:
		return done, fmt.Errorf("%w: %s", ErrLandConflict, strings.Join(p.ConflictFiles, ", "))
	case len(p.Dirty) > 0:
		return done, fmt.Errorf("%w: %s", ErrLandDirty, strings.Join(p.Dirty, ", "))
	}
	title := []rune(run.Title)
	if len(title) > 60 {
		title = append(title[:60], '…')
	}
	out, err := l.Land(ctx, p.Target, p.Branch, fmt.Sprintf("cera: 실행 #%d %s", runID, string(title)))
	if err != nil {
		return done, err
	}
	done.Commit, done.FastForward, done.Already = out.Commit, out.FastForward, out.Already
	commit := out.Commit
	if run.LandedCommit != "" {
		commit = run.LandedCommit
	}
	if err := e.st.MarkLanded(ctx, runID, p.Target, commit, map[string]any{
		"target": p.Target, "commit": out.Commit, "fast_forward": out.FastForward, "already": out.Already,
	}); err != nil && !errors.Is(err, store.ErrStale) {
		return done, err
	}
	if cleanup {
		done.Cleaned = e.cleanupRun(ctx, l, runID, p.Branch, p.Target)
	}
	e.notify()
	return done, nil
}

// cleanupRun은 실행 worktree, 남은 작업 worktree, 합쳐진 브랜치를 지운다. 실패한 것은 건너뛴다(사용자 변경을 지우지 않는다).
func (e *Engine) cleanupRun(ctx context.Context, l Lander, runID int64, branch, target string) []string {
	cleaned := []string{}
	tasks, _ := e.st.RunTasks(ctx, runID)
	for _, t := range tasks {
		if t.Worktree != "" && e.removeWorktree(ctx, t.Worktree, false) == nil {
			cleaned = append(cleaned, t.Worktree)
		}
	}
	if wt := e.runWorktree(runID); e.removeWorktree(ctx, wt, false) == nil {
		cleaned = append(cleaned, wt)
	}
	names := []string{}
	for _, t := range tasks {
		b := t.Branch
		if b == "" {
			b = taskBranch(t.ID)
		}
		names = append(names, b)
	}
	names = append(names, branch)
	for _, b := range names {
		if !internalBranch(b) { // 사용자의 브랜치는 지우지 않는다
			continue
		}
		if l.DeleteMergedBranch(ctx, b, target) == nil {
			cleaned = append(cleaned, b)
		}
	}
	return cleaned
}
