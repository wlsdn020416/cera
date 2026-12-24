package gitx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// 실행 결과를 대상 브랜치(보통 main)에 합치기.
// 충돌은 merge-tree로 미리 알아내므로 충돌이 있으면 아무 파일도 건드리지 않는다.

var (
	ErrLandConflict = errors.New("gitx: merge would conflict")
	ErrLandDirty    = errors.New("gitx: target worktree has uncommitted changes")
)

// LandPlan은 합치기 전 점검 결과다.
type LandPlan struct {
	Target, Branch       string
	TargetSHA, BranchSHA string
	Already              bool     // 이미 대상에 들어 있음
	FastForward          bool     // 대상이 실행 브랜치의 조상: 앞으로 감기만 하면 됨
	Conflicts            []string // 합치면 충돌하는 파일
	CheckedOutAt         string   // 대상 브랜치가 체크아웃된 작업 폴더(없으면 빈 값)
	Dirty                []string // 그 폴더의 커밋 안 된 변경(추적 중인 파일만)
}

// LandOutcome은 합친 결과다.
type LandOutcome struct {
	Commit      string
	FastForward bool
	Already     bool
}

// CurrentBranch는 주 작업 폴더에 체크아웃된 브랜치 이름이다(분리된 HEAD면 빈 값).
func (r *Repo) CurrentBranch(ctx context.Context) (string, error) {
	out, err := git(ctx, r.Root, "symbolic-ref", "--quiet", "--short", "HEAD")
	if exitCodeIs(err, 1) {
		return "", nil
	}
	return strings.TrimSpace(out), err
}

// PlanLand는 branch를 target에 합칠 수 있는지 본다. 아무것도 바꾸지 않는다.
func (r *Repo) PlanLand(ctx context.Context, target, branch string) (LandPlan, error) {
	p := LandPlan{Target: target, Branch: branch}
	var err error
	if p.TargetSHA, err = r.Head(ctx, "refs/heads/"+target); err != nil {
		return p, err
	}
	if p.BranchSHA, err = r.Head(ctx, "refs/heads/"+branch); err != nil {
		return p, err
	}
	if p.Already, err = r.isAncestor(ctx, p.BranchSHA, p.TargetSHA); err != nil {
		return p, err
	}
	if !p.Already {
		if p.FastForward, err = r.isAncestor(ctx, p.TargetSHA, p.BranchSHA); err != nil {
			return p, err
		}
	}
	if !p.Already && !p.FastForward {
		if _, p.Conflicts, err = r.mergeTree(ctx, p.TargetSHA, p.BranchSHA); err != nil {
			return p, err
		}
	}
	if p.CheckedOutAt, err = r.checkedOut(ctx, target); err != nil {
		return p, err
	}
	if p.CheckedOutAt != "" {
		if p.Dirty, err = trackedChanges(ctx, p.CheckedOutAt); err != nil {
			return p, err
		}
	}
	return p, nil
}

// Land는 branch를 target에 합친다. 앞으로 감기가 되면 그렇게 하고, 아니면 병합 커밋을 만든다.
// target이 체크아웃된 폴더가 있으면 그 폴더에서 git merge로(파일도 함께 바뀜), 없으면 참조만 옮긴다.
func (r *Repo) Land(ctx context.Context, target, branch, message string) (LandOutcome, error) {
	p, err := r.PlanLand(ctx, target, branch)
	if err != nil {
		return LandOutcome{}, err
	}
	if p.Already {
		return LandOutcome{Commit: p.TargetSHA, Already: true}, nil
	}
	if len(p.Conflicts) > 0 {
		return LandOutcome{}, ErrLandConflict
	}
	if len(p.Dirty) > 0 {
		return LandOutcome{}, ErrLandDirty
	}
	out := LandOutcome{FastForward: p.FastForward}
	if dir := p.CheckedOutAt; dir != "" {
		args := []string{"merge", "--ff-only", "--", p.BranchSHA}
		if !p.FastForward {
			args = []string{"merge", "--no-ff", "-m", message, "--", p.BranchSHA}
		}
		if _, err := git(ctx, dir, args...); err != nil {
			// 미리 확인했지만 그 사이 바뀌었을 수 있다: 반쯤 된 병합은 되돌린다.
			_, _ = git(ctx, dir, "merge", "--abort")
			return LandOutcome{}, err
		}
		out.Commit, err = (&Repo{Root: dir}).Head(ctx, "HEAD")
		return out, err
	}
	next := p.BranchSHA
	if !p.FastForward {
		tree, conflicts, err := r.mergeTree(ctx, p.TargetSHA, p.BranchSHA)
		if err != nil {
			return LandOutcome{}, err
		}
		if len(conflicts) > 0 {
			return LandOutcome{}, ErrLandConflict
		}
		c, err := git(ctx, r.Root, "commit-tree", tree, "-p", p.TargetSHA, "-p", p.BranchSHA, "-m", message)
		if err != nil {
			return LandOutcome{}, err
		}
		next = strings.TrimSpace(c)
	}
	// 옛 값을 함께 줘서 그 사이 대상이 바뀌었으면 실패하게 한다.
	if _, err := git(ctx, r.Root, "update-ref", "refs/heads/"+target, next, p.TargetSHA); err != nil {
		return LandOutcome{}, err
	}
	out.Commit = next
	return out, nil
}

// DeleteMergedBranch는 이미 합쳐진 브랜치만 지운다(git branch -d). 체크아웃된 브랜치는 git이 거부한다.
func (r *Repo) DeleteMergedBranch(ctx context.Context, name, into string) error {
	if ok, err := r.isAncestor(ctx, "refs/heads/"+name, "refs/heads/"+into); err != nil || !ok {
		return errors.Join(errors.New("gitx: branch is not merged"), err)
	}
	_, err := git(ctx, r.Root, "branch", "-D", "--", name)
	return err
}

func (r *Repo) isAncestor(ctx context.Context, a, b string) (bool, error) {
	_, err := git(ctx, r.Root, "merge-base", "--is-ancestor", a, b)
	if err == nil {
		return true, nil
	}
	if exitCodeIs(err, 1) {
		return false, nil
	}
	return false, err
}

// mergeTree는 작업 폴더 없이 병합 결과 트리를 만든다. 충돌이면 충돌 파일을 돌려준다.
func (r *Repo) mergeTree(ctx context.Context, a, b string) (tree string, conflicts []string, err error) {
	out, err := git(ctx, r.Root, "merge-tree", "--write-tree", "--name-only", "--no-messages", a, b)
	if err != nil && !exitCodeIs(err, 1) {
		return "", nil, err
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(out, "\r\n", "\n")), "\n")
	tree = strings.TrimSpace(lines[0])
	if err != nil { // 1: 충돌
		seen := map[string]bool{}
		for _, l := range lines[1:] {
			if l = strings.TrimSpace(l); l != "" && !seen[l] {
				seen[l] = true
				conflicts = append(conflicts, l)
			}
		}
		if len(conflicts) == 0 {
			conflicts = []string{"(알 수 없는 충돌)"}
		}
	}
	return tree, conflicts, nil
}

// checkedOut은 branch가 체크아웃된 작업 폴더 경로다.
func (r *Repo) checkedOut(ctx context.Context, branch string) (string, error) {
	list, err := git(ctx, r.Root, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", err
	}
	for _, record := range strings.Split(list, "\x00\x00") {
		dir := ""
		for _, field := range strings.Split(record, "\x00") {
			if v, ok := strings.CutPrefix(field, "worktree "); ok {
				dir = v
			}
			if field == "branch refs/heads/"+branch && dir != "" {
				return filepath.Clean(filepath.FromSlash(dir)), nil
			}
		}
	}
	return "", nil
}

// trackedChanges는 추적 중인 파일의 커밋 안 된 변경과 진행 중인 병합을 알려 준다.
func trackedChanges(ctx context.Context, dir string) ([]string, error) {
	out, err := git(ctx, dir, "status", "--porcelain", "--untracked-files=no", "-z")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, rec := range strings.Split(out, "\x00") {
		if len(rec) > 3 {
			files = append(files, rec[3:])
		}
	}
	if state, err := git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-path", "MERGE_HEAD"); err == nil {
		if _, err := os.Stat(strings.TrimSpace(state)); err == nil {
			files = append(files, "(병합이 진행 중입니다)")
		}
	}
	return files, nil
}
