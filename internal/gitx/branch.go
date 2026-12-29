package gitx

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
)

// 실행 결과를 합칠 브랜치를 고르고 만드는 부분이다. 어느 것도 작업 폴더·인덱스·HEAD를 바꾸지 않는다.

var ErrBadBranchName = errors.New("gitx: invalid branch name")

// Branch는 로컬 브랜치 하나다.
type Branch struct{ Name, SHA string }

// Branches는 로컬 브랜치 전부를 최근 커밋부터 돌려준다. 이름의 대소문자는 저장된 그대로다.
func (r *Repo) Branches(ctx context.Context) ([]Branch, error) {
	out, err := git(ctx, r.Root, "for-each-ref", "--sort=-committerdate", "--format=%(objectname) %(refname)", "refs/heads/")
	if err != nil {
		return nil, err
	}
	var list []Branch
	for line := range strings.Lines(out) {
		sha, ref, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
		if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
			list = append(list, Branch{Name: name, SHA: sha})
		}
	}
	return list, nil
}

// CheckBranchName은 새 브랜치 이름으로 쓸 수 있는지 본다.
func (r *Repo) CheckBranchName(ctx context.Context, name string) error {
	// "-"로 시작하면 옵션으로 읽힌다. HEAD는 예전 git이 허용한다.
	if name == "" || name == "HEAD" || strings.HasPrefix(name, "-") {
		return ErrBadBranchName
	}
	out, err := git(ctx, r.Root, "check-ref-format", "--branch", name)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// @{-1} 같은 줄임말은 다른 이름으로 풀리므로 그대로일 때만 받는다.
	if err != nil || strings.TrimRight(out, "\r\n") != name {
		return ErrBadBranchName
	}
	return nil
}

// CreateBranch는 sha에서 새 브랜치를 만든다. 이미 있으면 실패한다. mark는 나중에 우리가 만든 것인지 알아볼 기록이다.
func (r *Repo) CreateBranch(ctx context.Context, name, sha, mark string) error {
	_, err := git(ctx, r.Root, "update-ref", "--create-reflog", "-m", mark, "refs/heads/"+name, sha, "")
	return err
}

// Untouched는 브랜치가 mark로 만들어진 뒤 한 번도 움직이지 않았는지다.
func (r *Repo) Untouched(ctx context.Context, name, mark string) bool {
	out, err := git(ctx, r.Root, "log", "-g", "--format=%gs", "refs/heads/"+name, "--")
	return err == nil && strings.TrimRight(out, "\r\n") == mark
}

// DeleteNewBranch는 mark로 만들고 그대로인 브랜치만 지운다. 그 사이 옮겨졌거나 체크아웃됐으면 남긴다.
func (r *Repo) DeleteNewBranch(ctx context.Context, name, sha, mark string) error {
	at, err := r.checkedOut(ctx, name)
	if err != nil {
		return err
	}
	if at != "" || !r.Untouched(ctx, name, mark) {
		return errors.New("gitx: branch is in use")
	}
	_, err = git(ctx, r.Root, "update-ref", "-d", "refs/heads/"+name, sha)
	return err
}

// CheckedOut은 체크아웃된 브랜치마다 그 작업 폴더를 알려 준다.
func (r *Repo) CheckedOut(ctx context.Context) (map[string]string, error) {
	list, err := git(ctx, r.Root, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for record := range strings.SplitSeq(list, "\x00\x00") {
		dir := ""
		for field := range strings.SplitSeq(record, "\x00") {
			if v, ok := strings.CutPrefix(field, "worktree "); ok {
				dir = v
			}
			if b, ok := strings.CutPrefix(field, "branch refs/heads/"); ok && dir != "" && out[b] == "" {
				out[b] = filepath.Clean(filepath.FromSlash(dir))
			}
		}
	}
	return out, nil
}
