package engine

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/wlsdn020416/cera/internal/store"
)

// 실행 결과를 합칠 브랜치를 고르거나 만드는 부분이다. 사용자 폴더의 체크아웃은 바꾸지 않는다.

// Brancher는 브랜치 고르기를 지원하는 Git 어댑터다.
type Brancher interface {
	CurrentBranch(ctx context.Context) (string, error)
	Branches(ctx context.Context) ([]Branch, error)
	CheckBranchName(ctx context.Context, name string) error
	// CreateBranch는 이미 있으면 실패한다. mark는 Untouched가 알아볼 기록이다.
	CreateBranch(ctx context.Context, name, sha, mark string) error
	Untouched(ctx context.Context, name, mark string) bool
	DeleteNewBranch(ctx context.Context, name, sha, mark string) error
	CheckedOut(ctx context.Context) (map[string]string, error) // 브랜치 → 작업 폴더
}

// Branch는 로컬 브랜치 하나다.
type Branch struct{ Name, SHA string }

// BranchChoice.Mode 값.
const (
	BranchCurrent  = "current"  // 화면이 보여 준 지금 브랜치(Current)
	BranchExisting = "existing" // 기존 브랜치 Name
	BranchNew      = "new"      // 새 브랜치 Name. Current의 최신 커밋에서 만든다
)

// BranchChoice는 결과를 합칠 브랜치 선택이다.
type BranchChoice struct {
	Mode string `json:"mode"` // current | existing | new
	Name string `json:"name"` // existing, new의 브랜치 이름
	// Current는 화면이 보여 준 지금 브랜치다. 비면(분리된 HEAD, CLI) 실행할 때의 HEAD를 쓴다.
	Current string `json:"current"`
}

// BranchError는 고른 브랜치로 실행할 수 없는 이유다. 사용자가 다시 고르면 된다.
type BranchError struct{ msg string }

func (e *BranchError) Error() string { return e.msg }

func branchErr(format string, a ...any) error { return &BranchError{fmt.Sprintf(format, a...)} }

// internalBranch는 Cera가 만들고 지우는 브랜치인지다. 대소문자를 가리지 않는 파일 시스템에서는 Cera/도 같은 곳이다.
func internalBranch(name string) bool {
	head, _, _ := strings.Cut(name, "/")
	return strings.EqualFold(head, "cera")
}

// normalize는 입력을 다듬는다. nil이면 브랜치를 고르지 않은 요청이다.
func (c *BranchChoice) normalize() (*BranchChoice, error) {
	if c == nil {
		return nil, nil
	}
	n := BranchChoice{Mode: c.Mode, Name: strings.TrimSpace(c.Name), Current: strings.TrimSpace(c.Current)}
	switch n.Mode {
	case BranchCurrent:
		if n.Current == "" { // 분리된 HEAD: 고르지 않은 것과 같다
			return nil, nil
		}
		n.Name = n.Current
	case BranchExisting, BranchNew:
		if n.Name == "" {
			return nil, branchErr("브랜치 이름을 입력하세요")
		}
	default:
		return nil, branchErr("브랜치 선택 방식이 올바르지 않습니다: %q", n.Mode)
	}
	if internalBranch(n.Name) {
		return nil, branchErr("cera/ 브랜치는 Cera가 만들고 지우는 브랜치라 쓸 수 없습니다: %s", n.Name)
	}
	return &n, nil
}

// matches는 이미 확정된 실행에 다시 온 요청이 처음 고른 브랜치와 같은지 본다.
func (c *BranchChoice) matches(run store.Run) error {
	if c == nil || c.Name == run.BaseBranch {
		return nil
	}
	if run.BaseBranch == "" {
		return branchErr("실행 #%d은 이미 시작해 브랜치를 바꿀 수 없습니다", run.ID)
	}
	return branchErr("실행 #%d은 이미 %s 브랜치로 시작해 바꿀 수 없습니다", run.ID, run.BaseBranch)
}

func (e *Engine) brancher() (Brancher, error) {
	b, ok := e.git.(Brancher)
	if !ok {
		return nil, errors.New("this git backend cannot choose branches")
	}
	return b, nil
}

func findBranch(list []Branch, name string) (string, bool) {
	i := slices.IndexFunc(list, func(b Branch) bool { return b.Name == name })
	if i < 0 {
		return "", false
	}
	return list[i].SHA, true
}

// overlaps는 두 이름이 함께 있을 수 없는지 본다(feat와 feat/x). 대소문자만 다른 이름도 겹친 것으로 본다.
func overlaps(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// BranchMark는 이 실행이 만든 브랜치를 알아볼 기록이다. 실행 번호가 다시 쓰여도 구분되게 만든 시각을 넣는다.
func BranchMark(run store.Run) string {
	return fmt.Sprintf("cera: run %d (%d)", run.ID, run.CreatedMs)
}

type branchPick struct {
	name, sha string
	undo      func() // 확정하지 못했을 때 새로 만든 브랜치를 지운다
}

// pickBranch는 고른 브랜치를 확인하고 새 브랜치면 만든다. 엔진 잠금 안에서 부른다.
func (e *Engine) pickBranch(ctx context.Context, run store.Run, c BranchChoice) (branchPick, error) {
	pick := branchPick{name: c.Name, undo: func() {}}
	g, err := e.brancher()
	if err != nil {
		return pick, err
	}
	list, err := g.Branches(ctx)
	if err != nil {
		return pick, err
	}
	if c.Mode != BranchNew {
		sha, ok := findBranch(list, c.Name)
		if !ok {
			return pick, branchErr("%s 브랜치가 없습니다. 브랜치를 다시 골라 주세요", c.Name)
		}
		pick.sha = sha
		return pick, nil
	}

	if err := g.CheckBranchName(ctx, c.Name); ctx.Err() != nil {
		return pick, ctx.Err()
	} else if err != nil {
		return pick, branchErr("브랜치 이름으로 쓸 수 없습니다: %s", c.Name)
	}
	if c.Current != "" {
		sha, ok := findBranch(list, c.Current)
		if !ok {
			return pick, branchErr("새 브랜치를 시작할 %s 브랜치가 없습니다. 다시 골라 주세요", c.Current)
		}
		pick.sha = sha
	} else if pick.sha, err = e.git.Head(ctx, "HEAD"); err != nil {
		return pick, fmt.Errorf("read HEAD: %w", err)
	}

	// 만드는 중에 요청이 끊겨도 만들었는지 모르는 상태가 되지 않게 끝까지 한다.
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	mark := BranchMark(run)
	if sha, ok := findBranch(list, c.Name); ok && g.Untouched(bg, c.Name, mark) {
		// 만든 직후 데몬이 꺼져 확정하지 못한 브랜치다. 지금 시작점에서 다시 만든다.
		if g.DeleteNewBranch(bg, c.Name, sha, mark) == nil {
			list = slices.DeleteFunc(list, func(b Branch) bool { return b.Name == c.Name })
		}
	}
	for _, b := range list {
		if strings.EqualFold(b.Name, c.Name) {
			return pick, branchErr("이미 있는 브랜치 이름입니다: %s", b.Name)
		}
		if overlaps(b.Name, c.Name) {
			return pick, branchErr("%s 브랜치가 있어 %s 이름을 쓸 수 없습니다", b.Name, c.Name)
		}
	}
	if err := g.CreateBranch(bg, c.Name, pick.sha, mark); err != nil {
		return pick, branchErr("%s 브랜치를 만들지 못했습니다: %v", c.Name, err)
	}
	pick.undo = func() {
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		// 오류를 받았어도 저장은 됐을 수 있다. 확정된 실행의 브랜치는 지우지 않는다.
		if now, err := e.st.Run(bg, run.ID); err != nil || now.State != "draft" && now.BaseBranch == c.Name {
			return
		}
		if err := g.DeleteNewBranch(bg, c.Name, pick.sha, mark); err != nil {
			e.log.Printf("run %d: 새 브랜치 %s 정리 실패: %v", run.ID, c.Name, err)
		}
	}
	return pick, nil
}

// checkTarget은 합칠 브랜치가 아직 있는지 본다.
func (e *Engine) checkTarget(ctx context.Context, name string) error {
	g, err := e.brancher()
	if err != nil { // 확인할 수 없는 백엔드는 합칠 때 스스로 확인한다
		return nil
	}
	list, err := g.Branches(ctx)
	if err != nil {
		return err
	}
	if _, ok := findBranch(list, name); !ok {
		return branchErr("합칠 브랜치 %s가 없습니다. 같은 이름의 브랜치를 다시 만들면 합칠 수 있습니다.", name)
	}
	return nil
}

// checkQueuedBranch는 확정했지만 아직 시작하지 못한 실행의 브랜치가 없어졌으면 초안으로 되돌려 다시 고르게 한다.
func (e *Engine) checkQueuedBranch(ctx context.Context, run store.Run) error {
	var gone *BranchError
	if err := e.checkTarget(ctx, run.BaseBranch); !errors.As(err, &gone) {
		return err
	}
	if err := e.st.SetRun(ctx, run.ID, []string{"queued"}, "draft", map[string]any{"base_branch": "", "base_commit": nil}, nil); err != nil {
		return err
	}
	e.notify()
	return branchErr("%s 브랜치가 없습니다. 브랜치를 다시 골라 주세요", run.BaseBranch)
}

// continueStarts는 브랜치를 골라 확정한 직후 데몬이 꺼져 시작하지 못한 실행을 이어서 시작한다.
func (e *Engine) continueStarts(ctx context.Context) {
	runs, err := e.st.Runs(ctx, "queued")
	if err != nil {
		e.log.Printf("queued runs: %v", err)
		return
	}
	for _, run := range slices.Backward(runs) { // 오래된 것부터
		if run.BaseBranch == "" { // 확정만 한 예전 방식 실행은 사용자가 시작한다
			continue
		}
		if _, err := e.StartRun(ctx, run.ID); err != nil {
			e.log.Printf("run %d: %v", run.ID, err)
		}
	}
}

// ---- 조회 ----

// BranchOption은 고를 수 있는 브랜치다.
type BranchOption struct {
	Name       string `json:"name"`
	CheckedOut bool   `json:"checked_out"` // 어느 작업 폴더에 열려 있다(합치면 그 폴더의 파일도 바뀐다)
}

// BranchView는 브랜치 고르기 화면에 필요한 정보다.
type BranchView struct {
	Current   string         `json:"current"`   // 프로젝트 폴더에 체크아웃된 브랜치(분리된 HEAD면 빈 값)
	Detached  bool           `json:"detached"`  // 분리된 HEAD
	Commit    string         `json:"commit"`    // 지금 체크아웃된 커밋(커밋이 없으면 빈 값)
	Branches  []BranchOption `json:"branches"`  // 로컬 브랜치(cera/ 제외, 최근 커밋부터)
	Suggested string         `json:"suggested"` // 새 브랜치 이름 제안(초안 실행을 줬을 때)
}

// Branches는 고를 수 있는 브랜치와 지금 브랜치를 알려 준다. runID가 초안이면 새 브랜치 이름도 제안한다.
func (e *Engine) Branches(ctx context.Context, runID int64) (BranchView, error) {
	v := BranchView{Branches: []BranchOption{}}
	g, err := e.brancher()
	if err != nil {
		return v, err
	}
	if v.Current, err = g.CurrentBranch(ctx); err != nil {
		return v, err
	}
	v.Detached = v.Current == ""
	v.Commit, _ = e.git.Head(ctx, "HEAD") // 첫 커밋 전이면 없다
	list, err := g.Branches(ctx)
	if err != nil {
		return v, err
	}
	open, err := g.CheckedOut(ctx)
	if err != nil {
		return v, err
	}
	for _, b := range list {
		if !internalBranch(b.Name) {
			v.Branches = append(v.Branches, BranchOption{Name: b.Name, CheckedOut: open[b.Name] != ""})
		}
	}
	if runID == 0 {
		return v, nil
	}
	run, err := e.st.Run(ctx, runID)
	if err != nil {
		return v, err
	}
	if run.State == "draft" {
		v.Suggested = suggestBranch(ctx, g, run, list)
	}
	return v, nil
}

// 제안은 짧은 영어 이름만 쓴다. 사용자가 직접 적는 이름에는 이 제한이 없다.
var suggestable = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,59}$`)

func suggestBranch(ctx context.Context, g Brancher, run store.Run, list []Branch) string {
	mark := BranchMark(run)
	names := []string{fmt.Sprintf("work/run-%d", run.ID), fmt.Sprintf("work-run-%d", run.ID)} // 뒤는 work 브랜치가 있을 때
	if s := strings.ToLower(run.BranchSuggestion); suggestable.MatchString(s) && !internalBranch(s) && g.CheckBranchName(ctx, s) == nil {
		names = append([]string{s}, names...)
	}
	for _, base := range names {
		for n := 1; n <= len(list)+1; n++ {
			name := base
			if n > 1 {
				name = fmt.Sprintf("%s-%d", base, n)
			}
			free := !slices.ContainsFunc(list, func(b Branch) bool {
				// 확정하지 못하고 남은 이 실행의 브랜치는 그대로 다시 쓸 수 있다.
				return overlaps(b.Name, name) && !(b.Name == name && g.Untouched(ctx, name, mark))
			})
			if free {
				return name
			}
		}
	}
	return ""
}

// Heads는 실행 목록에 합칠 브랜치를 보여 주려고 한 번 읽어 둔 체크아웃 상태다.
type Heads struct {
	current string
	open    map[string]string
}

// Heads는 지금 체크아웃 상태를 읽는다. 읽지 못해도 목록은 보여야 하므로 빈 값으로 둔다.
func (e *Engine) Heads(ctx context.Context) Heads {
	g, err := e.brancher()
	if err != nil {
		return Heads{}
	}
	var h Heads
	h.current, _ = g.CurrentBranch(ctx)
	h.open, _ = g.CheckedOut(ctx)
	return h
}

// Target은 실행의 합칠 브랜치와 그 브랜치가 체크아웃돼 있는지다. 합치기(landTarget)와 같은 순서로 정한다.
func (h Heads) Target(run store.Run) (string, bool) {
	name := run.LandedInto
	if name == "" {
		name = run.BaseBranch
	}
	if name == "" && !in(run.State, "draft", "queued") {
		name = h.current
	}
	return name, name != "" && h.open[name] != ""
}
