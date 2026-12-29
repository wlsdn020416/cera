// Package engine은 실행·작업 상태 기계다(설계 5장). 모델을 부르는 일은 Judge에만 맡기고,
// 작업자 실행은 Runtime, 저장소 조작은 Git 인터페이스로만 한다(설계 15장 P2: hc·git 세부에 기대지 않음).
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wlsdn020416/cera/internal/agents"
	"github.com/wlsdn020416/cera/internal/store"
)

// ---- 엔진이 쓰는 바깥 세계 ----

// Runtime은 작업자를 띄우고 말을 거는 쪽이다(기본 구현: daemon의 hc 어댑터).
type Runtime interface {
	Start(ctx context.Context, spec StartSpec) (Worker, error)
	// FindByKey는 멱등성 키 라벨(cera.key)로 이미 띄운 작업자를 찾는다. 없으면 nil.
	FindByKey(ctx context.Context, key string) (*Worker, error)
	// Get은 주소의 터미널을 돌려준다. 없으면 nil.
	Get(ctx context.Context, address string) (*Worker, error)
	Send(ctx context.Context, address, text string) (SendOutcome, error)
	Tail(ctx context.Context, address string, lines int) (string, error)
	// Stop은 작업자 터미널을 끝내고 지운다(병합이 끝난 뒤 정리). 이미 없으면 nil.
	Stop(ctx context.Context, address string) error
}

// StartSpec은 작업자 실행 내용이다.
type StartSpec struct {
	Key    string
	Name   string
	Cwd    string
	Argv   []string
	Labels map[string]string
}

// Worker는 작업자의 현재 모습이다.
type Worker struct {
	Address  string
	Live     bool
	Lost     bool   // 살아 있지 않을 때: 프로그램이 스스로 끝난 게 아니라 재부팅 등으로 사라짐
	Status   string // idle, working, done, blocked, error, ""(보고 안 함)
	Kind     string // blocked일 때 permission, question, auth
	Message  string // hc가 전달한 에이전트의 상태 설명
	StatusMs int64  // 지금 상태가 된 시각(모르면 0)
	Turn     uint64 // working에서 벗어날 때마다 오른다
	Labels   map[string]string
}

// SendOutcome은 전송 결과다.
type SendOutcome struct {
	Delivered string // started, pasted
	Turn      uint64
}

// ErrBlocked는 작업자가 답을 기다리고 있어 전송하지 않았을 때 Runtime이 돌려준다.
var ErrBlocked = errors.New("worker is waiting for an answer")

// ErrOffline은 hc에 붙어 있지 않아 작업자를 다룰 수 없을 때 Runtime이 돌려준다.
var ErrOffline = errors.New("not connected to herdr-core")

// ErrGone은 말을 걸 작업자가 이미 없을 때다.
var ErrGone = errors.New("작업자 터미널이 없습니다")

// Git은 저장소 조작이다(기본 구현: internal/gitx).
type Git interface {
	Head(ctx context.Context, ref string) (string, error)
	EnsureBranch(ctx context.Context, name, from string) error
	EnsureWorktree(ctx context.Context, path, branch string) error
	Dirty(ctx context.Context, path string) ([]string, error)
	Commits(ctx context.Context, base, branch string) ([]string, error) // SHA, 오래된 것부터
	ChangedFiles(ctx context.Context, base, branch string) ([]string, error)
	DiffStat(ctx context.Context, base, branch string) (string, error)
	Diff(ctx context.Context, base, branch string, maxBytes int) (string, bool, error)
	OutOfScope(files, globs []string) []string
	CheckWorktree(ctx context.Context, path, sha string) error
	RemoveWorktree(ctx context.Context, path string, force bool) error
	Merge(ctx context.Context, worktree, target, sha, message string) (MergeOutcome, error)
}

// MergeOutcome은 병합 결과다.
type MergeOutcome struct {
	Commit        string
	Conflict      bool
	AlreadyMerged bool
	Files         []string
}

// Judge는 판단 호출이다(기본 구현: internal/judge).
type Judge interface {
	Plan(ctx context.Context, goal, repoSummary, rules string) (PlanDraft, error)
	Review(ctx context.Context, runID int64, items []ReviewItem) (ReviewResult, error)
}

// PlanDraft는 계획 판단의 결과다.
type PlanDraft struct {
	Summary string
	Branch  string // 새 브랜치 이름 제안(없을 수 있다)
	Tasks   []store.NewTask
}

// ReviewItem은 리뷰 묶음의 작업 하나다.
type ReviewItem struct {
	TaskID                                           int64
	Title, Spec, Report, DiffStat, Diff, CheckOutput string
}

// ReviewResult는 리뷰 판단의 결과다.
type ReviewResult struct {
	Verdict  string    `json:"verdict"`
	Summary  string    `json:"summary"`
	Findings []Finding `json:"findings"`
}

// Finding은 리뷰가 찾은 문제 하나다.
type Finding struct {
	TaskID   int64  `json:"task_id"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Severity string `json:"severity"`
	Reason   string `json:"reason"`
}

// ---- 설정 ----

// Config는 프로젝트별 엔진 설정이다(.cera/config.json에서 덮어쓴다).
type Config struct {
	AgentSettings    func() agents.Settings `json:"-"`
	WorkerDone       func(agent string)     `json:"-"` // 작업자가 일을 끝냈거나 멈췄을 때. 바로 돌아와야 한다
	AutoMergeChecked bool                   `json:"-"`
	Root             string                 `json:"-"`
	CeraExe          string                 `json:"-"` // 작업자가 cera report에 쓸 실행 파일 경로
	Concurrency      int                    `json:"concurrency"`
	MaxAttempts      int                    `json:"max_attempts"`
	Agents           map[string][]string    `json:"agents"` // 에이전트 이름 → 실행 명령(첫 지시는 끝에 붙는다)
	DefaultAgent     string                 `json:"default_agent"`
	// Sizes는 에이전트별·작업 크기별로 실행 명령에 덧붙일 옵션이다(모델 고르기). 예: claude.small = ["--model","haiku"].
	Sizes           map[string]map[string][]string `json:"sizes"`
	WorkTimeoutMin  int                            `json:"work_timeout_min"`
	CheckTimeoutSec int                            `json:"check_timeout_sec"`
	StartTimeoutSec int                            `json:"start_timeout_sec"` // dispatched에서 working이 될 때까지
	// Worktree는 worktree를 만든 뒤 할 준비다(git에 없는 node_modules·생성 코드 등). setup.go.
	Worktree WorktreeSetup `json:"worktree"`
	// WorkerFile은 작업자 설정(스킬·MCP·auto mode) 파일이다. 작업자를 띄울 때마다 새로 읽는다(빈 값이면 모두 끔).
	WorkerFile string        `json:"-"`
	Language   func() string `json:"-"` // 데몬이 정한 응답 언어
}

// DefaultConfig는 기본 설정이다.
func DefaultConfig(root, ceraExe string) Config {
	return Config{
		Root: root, CeraExe: ceraExe, Concurrency: 2, MaxAttempts: 3, DefaultAgent: "claude",
		Agents: map[string][]string{
			"claude": {"claude", "--permission-mode", "acceptEdits"},
			"codex":  {"codex", "--no-daemon"},
		},
		Sizes: map[string]map[string][]string{
			"claude": {"small": {"--model", "haiku"}, "medium": {"--model", "sonnet"}, "large": {"--model", "opus"}},
			"codex": {
				"small":  {"-c", "model_reasoning_effort=\"low\""},
				"medium": {"-c", "model_reasoning_effort=\"medium\""},
				"large":  {"-c", "model_reasoning_effort=\"high\""},
			},
		},
		WorkTimeoutMin: 60, CheckTimeoutSec: 600, StartTimeoutSec: 120,
	}
}

// SizeArgs는 에이전트와 크기에 맞는 덧붙일 옵션이다(없으면 nil: 에이전트 기본 모델).
func (c Config) SizeArgs(agent, size string) []string {
	return append([]string(nil), c.Sizes[agent][size]...)
}

// LoadConfig는 기본 설정 위에 <root>/.cera/config.json을 덮어쓴다(없으면 기본값).
func LoadConfig(root, ceraExe string) (Config, error) {
	cfg := DefaultConfig(root, ceraExe)
	// Only the daemon operator can opt in. Never take this flag from the repository.
	if target := os.Getenv("CERA_AUTO_MERGE_ROOT"); filepath.IsAbs(target) && filepath.Clean(target) == filepath.Clean(root) {
		cfg.AutoMergeChecked = true
	}
	b, err := os.ReadFile(filepath.Join(root, ".cera", "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	var over Config
	if err := json.Unmarshal(b, &over); err != nil {
		return cfg, fmt.Errorf(".cera/config.json: %w", err)
	}
	if validConcurrency(over.Concurrency) {
		cfg.Concurrency = over.Concurrency
	}
	if !over.Worktree.empty() {
		cfg.Worktree = over.Worktree
	}
	if over.MaxAttempts > 0 {
		cfg.MaxAttempts = over.MaxAttempts
	}
	if over.DefaultAgent != "" {
		cfg.DefaultAgent = over.DefaultAgent
	}
	if over.WorkTimeoutMin > 0 {
		cfg.WorkTimeoutMin = over.WorkTimeoutMin
	}
	if over.CheckTimeoutSec > 0 {
		cfg.CheckTimeoutSec = over.CheckTimeoutSec
	}
	if over.StartTimeoutSec > 0 {
		cfg.StartTimeoutSec = over.StartTimeoutSec
	}
	for k, v := range over.Agents {
		if len(v) > 0 {
			cfg.Agents[k] = v
		}
	}
	// 크기별 옵션은 에이전트·크기 단위로 덮어쓴다. 빈 배열 []이면 그 크기에서 에이전트 기본 모델을 쓴다.
	for agent, sizes := range over.Sizes {
		if cfg.Sizes[agent] == nil {
			cfg.Sizes[agent] = map[string][]string{}
		}
		for size, args := range sizes {
			if args != nil {
				cfg.Sizes[agent][size] = args
			}
		}
	}
	return cfg, nil
}

// ---- 엔진 ----

// Engine은 프로젝트 하나의 상태 기계다. 상태 변경은 모두 store의 조건부 전이로 한다.
type Engine struct {
	cfg    Config
	st     *store.Store
	git    Git
	judge  Judge
	rt     Runtime
	log    *log.Logger
	notify func() // 상태가 바뀌면 부른다(데몬이 화면에 알린다)
	now    func() time.Time

	sessionOf func(store.TaskRow, store.Run) string // 이어 갈 수 있는 이전 대화 ID
	held      atomic.Bool

	kickc     chan struct{}
	mu        sync.Mutex // step·보고·결정을 한 줄로 세운다
	busy      map[string]bool
	busyMu    sync.Mutex
	wg        sync.WaitGroup
	runChecks func(ctx context.Context, dir, line string, timeout time.Duration) (string, bool, error)
	prepMu    sync.Mutex
	prepared  map[string]string // worktree → 적용한 준비 설정(같은 준비를 두 번 하지 않는다)
}

// New는 엔진을 만든다. Loop를 돌려야 실행이 진행된다.
func New(cfg Config, st *store.Store, git Git, judge Judge, rt Runtime, logger *log.Logger, notify func()) *Engine {
	if cfg.WorkTimeoutMin <= 0 {
		cfg.WorkTimeoutMin = 60
	}
	if logger == nil {
		logger = log.New(os.Stderr, "cera engine: ", log.LstdFlags)
	}
	if notify == nil {
		notify = func() {}
	}
	return &Engine{cfg: cfg, st: st, git: git, judge: judge, rt: rt, log: logger, notify: notify, now: time.Now,
		kickc: make(chan struct{}, 1), busy: map[string]bool{}, runChecks: runCheck, sessionOf: findSession, prepared: map[string]string{}}
}

// Config는 현재 설정이다.
func (e *Engine) Config() Config {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

// Kick은 다음 단계를 바로 돌게 한다.
func (e *Engine) Kick() {
	select {
	case e.kickc <- struct{}{}:
	default:
	}
}

// Loop는 ctx가 끝날 때까지 실행을 진행한다(신호 또는 5초마다).
func (e *Engine) Loop(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	e.continueStarts(ctx)
	for {
		if err := e.Step(ctx); err != nil && ctx.Err() == nil {
			e.log.Printf("step: %v", err)
		}
		select {
		case <-ctx.Done():
			e.wg.Wait()
			return
		case <-e.kickc:
		case <-t.C:
		}
	}
}

// Wait는 뒤에서 도는 검사·리뷰·병합이 끝날 때까지 기다린다(시험용).
func (e *Engine) Wait() { e.wg.Wait() }

// background는 key가 이미 돌고 있지 않을 때만 fn을 뒤에서 돌린다.
func (e *Engine) background(key string, fn func()) {
	e.busyMu.Lock()
	if e.busy[key] {
		e.busyMu.Unlock()
		return
	}
	e.busy[key] = true
	e.busyMu.Unlock()
	e.wg.Add(1)
	go func() {
		defer func() {
			e.busyMu.Lock()
			delete(e.busy, key)
			e.busyMu.Unlock()
			e.wg.Done()
			e.notify()
			e.Kick()
		}()
		fn()
	}()
}

// ---- 경로 ----

func (e *Engine) ceraDir(parts ...string) string {
	return filepath.Join(append([]string{e.cfg.Root, ".cera"}, parts...)...)
}
func (e *Engine) specPath(id int64) string     { return e.ceraDir("tasks", fmt.Sprintf("%d.md", id)) }
func (e *Engine) taskWorktree(id int64) string { return e.ceraDir("worktrees", fmt.Sprintf("t%d", id)) }
func (e *Engine) runWorktree(id int64) string {
	return e.ceraDir("worktrees", fmt.Sprintf("run-%d", id))
}
func taskBranch(id int64) string { return fmt.Sprintf("cera/t%d", id) }
func runBranch(id int64) string  { return fmt.Sprintf("cera/run-%d", id) }

// ---- 계획 ----

// CreatePlan은 계획 판단을 부르고 draft 실행으로 남긴다. 지시 파일도 쓴다.
func (e *Engine) CreatePlan(ctx context.Context, goal string) (store.Run, []store.TaskRow, error) {
	return e.CreatePlanFor(ctx, goal, goal)
}

// CreatePlanFor는 brief로 계획하고 실행 목록에는 goal로 남긴다.
func (e *Engine) CreatePlanFor(ctx context.Context, goal, brief string) (store.Run, []store.TaskRow, error) {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return store.Run{}, nil, errors.New("goal is empty")
	}
	planStart := time.Now().UnixMilli()
	lang := e.language()
	draft, err := e.judge.Plan(ctx, strings.TrimSpace(brief), repoSummary(e.cfg.Root), repoRules(e.cfg.Root))
	if err != nil {
		return store.Run{}, nil, fmt.Errorf("plan: %w", err)
	}
	if len(draft.Tasks) == 0 {
		return store.Run{}, nil, errors.New("plan: judge returned no tasks")
	}
	worker := e.preferences().Worker
	for i := range draft.Tasks {
		if worker != "auto" {
			draft.Tasks[i].Agent = worker
		}
		if _, ok := e.cfg.Agents[draft.Tasks[i].Agent]; !ok {
			draft.Tasks[i].Agent = e.cfg.DefaultAgent
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	run, rows, err := e.st.CreateRun(ctx, goal, draft.Summary, e.cfg.Root, draft.Tasks, e.specPath)
	if err != nil {
		return run, nil, err
	}
	if err := e.st.ClaimPlanJudgment(ctx, run.ID, planStart); err != nil {
		e.log.Printf("run %d: plan usage: %v", run.ID, err)
	}
	if name := strings.TrimSpace(draft.Branch); name != "" { // 쓸 수 있는지는 보여 줄 때 본다
		if err := e.st.SetBranchSuggestion(ctx, run.ID, name); err != nil {
			e.log.Printf("run %d: branch suggestion: %v", run.ID, err)
		}
	}
	for _, t := range rows {
		if err := e.writeSpec(t, lang); err != nil {
			return run, rows, err
		}
	}
	e.notify()
	return run, rows, nil
}

// AcceptPlan은 draft 실행을 확정한다(queued). 이미 확정됐으면 그대로 둔다(멱등).
func (e *Engine) AcceptPlan(ctx context.Context, runID int64) (store.Run, error) {
	return e.AcceptWithPolicy(ctx, runID, e.cfg.AutoMergeChecked)
}

// AcceptWithPolicy는 최초 계획 확정과 병합 정책 저장을 같은 트랜잭션으로 처리한다.
// 중복된 시작 요청이나 일시 정지 후 재개로는 이미 고른 정책을 바꾸지 않는다.
func (e *Engine) AcceptWithPolicy(ctx context.Context, runID int64, auto bool) (store.Run, error) {
	return e.AcceptOnBranch(ctx, runID, auto, nil)
}

// AcceptOnBranch는 합칠 브랜치까지 정해 계획을 확정한다. choice가 nil이면 브랜치를 고르지 않은 요청이다.
// 브랜치를 쓸 수 없으면 *BranchError를 돌려주고 초안으로 남긴다. 이미 확정된 실행의 브랜치는 바꾸지 않는다.
func (e *Engine) AcceptOnBranch(ctx context.Context, runID int64, auto bool, choice *BranchChoice) (store.Run, error) {
	choice, err := choice.normalize()
	if err != nil {
		return store.Run{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	run, err := e.st.Run(ctx, runID)
	if err != nil {
		return run, err
	}
	if run.State != "draft" {
		return run, choice.matches(run)
	}
	tasks, err := e.st.RunTasks(ctx, runID)
	if err != nil {
		return run, err
	}
	lang := e.language()
	for _, t := range tasks {
		if err := e.writeSpec(t, lang); err != nil {
			return run, err
		}
	}
	fields, data := map[string]any{"auto_merge": auto}, map[string]any{"auto_merge": auto}
	undo := func() {}
	if choice != nil {
		pick, err := e.pickBranch(ctx, run, *choice)
		if err != nil {
			return run, err
		}
		fields["base_branch"], fields["base_commit"] = pick.name, pick.sha
		data["base_branch"], data["new_branch"] = pick.name, choice.Mode == BranchNew
		undo = pick.undo
	}
	err = e.st.SetRun(ctx, runID, []string{"draft"}, "queued", fields, data)
	if err != nil {
		undo()
	}
	if err != nil && !errors.Is(err, store.ErrStale) {
		return store.Run{}, err
	}
	e.notify()
	return e.st.Run(ctx, runID)
}

// StartRun은 실행 브랜치와 병합용 worktree를 만들고 실행을 시작한다(queued, paused → running). 멱등.
func (e *Engine) StartRun(ctx context.Context, runID int64) (store.Run, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	run, err := e.st.Run(ctx, runID)
	if err != nil {
		return run, err
	}
	switch run.State {
	case "running":
		return run, nil
	case "draft":
		return run, errors.New("plan is not accepted yet")
	case "done", "cancelled":
		return run, fmt.Errorf("run %d is %s", runID, run.State)
	}
	if run.State == "queued" && run.BaseBranch != "" {
		if err := e.checkQueuedBranch(ctx, run); err != nil {
			return run, err
		}
	}
	base, branch := run.BaseCommit, run.Branch
	if branch == "" {
		branch = runBranch(runID)
	}
	if base == "" {
		if base, err = e.git.Head(ctx, "HEAD"); err != nil {
			return run, fmt.Errorf("read HEAD: %w", err)
		}
	}
	if err := e.git.EnsureBranch(ctx, branch, base); err != nil {
		return run, err
	}
	if err := e.git.EnsureWorktree(ctx, e.runWorktree(runID), branch); err != nil {
		return run, err
	}
	if err := e.prepareWorktree(ctx, e.runWorktree(runID)); err != nil {
		return run, err
	}
	fields := map[string]any{"base_commit": base, "branch": branch}
	// 합칠 대상: 처음 시작할 때 체크아웃돼 있던 브랜치를 기록한다.
	if run.BaseBranch == "" {
		if l, ok := e.git.(Lander); ok {
			if b, err := l.CurrentBranch(ctx); err == nil && b != "" {
				fields["base_branch"] = b
			}
		}
	}
	if err := e.st.SetRun(ctx, runID, []string{"queued", "paused"}, "running", fields, nil); err != nil && !errors.Is(err, store.ErrStale) {
		return run, err
	}
	e.notify()
	e.Kick()
	return e.st.Run(ctx, runID)
}

// StopRun은 새 작업 배정을 멈춘다. 돌고 있는 작업자는 그대로 둔다.
func (e *Engine) StopRun(ctx context.Context, runID int64) (store.Run, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.st.SetRun(ctx, runID, []string{"running"}, "paused", nil, nil); err != nil && !errors.Is(err, store.ErrStale) {
		return store.Run{}, err
	}
	e.notify()
	return e.st.Run(ctx, runID)
}

// ---- 지시 파일 ----

func (e *Engine) language() string {
	if e.cfg.Language != nil {
		return e.cfg.Language()
	}
	return "ko"
}

func (e *Engine) reportCommands(agent string, id int64, attempt int, status, summary string) string {
	if agent == "claude" { // Claude 작업자는 PATH에 cera가 있다(claudeSettings). 이 형태만 미리 허용된다.
		return fmt.Sprintf(`cera report %d --attempt %d --status %s --summary "%s"`, id, attempt, status, summary)
	}
	cmd := fmt.Sprintf(`"%s" report %d --attempt %d --status %s --summary "%s"`, e.ceraExe(), id, attempt, status, summary)
	return "PowerShell: & " + cmd + "\ncmd/sh: " + cmd
}

func specBody(t store.TaskRow) (string, error) {
	if t.SpecBody != nil {
		return *t.SpecBody, nil
	}
	// 이전 DB에는 본문이 없으므로 완전한 기존 파일에서만 복원한다.
	b, err := os.ReadFile(t.SpecPath)
	if err != nil {
		return "", err
	}
	md := strings.ReplaceAll(string(b), "\r\n", "\n")
	start, report := "\n## 내용\n", "\n## 보고\n"
	if strings.HasPrefix(md, "# Task ") {
		start, report = "\n## Instructions\n", "\n## Report\n"
	}
	_, rest, ok := strings.Cut(md, start)
	end := strings.LastIndex(rest, report)
	if !ok || end < 0 {
		return "", fmt.Errorf("작업 %d 지시 파일이 불완전합니다", t.ID)
	}
	return strings.TrimSpace(rest[:end]), nil
}

func (e *Engine) writeSpec(t store.TaskRow, lang string) error {
	body, err := specBody(t)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(t.SpecPath), 0o755); err != nil {
		return err
	}
	format, scope, check := specKO, "제한 없음", "(없음)"
	done, blocked, failed := "한 줄 요약", "무엇이 필요한지", "이유"
	if lang == "en" {
		format, scope, check = specEN, "No restrictions", "(none)"
		done, blocked, failed = "one-line summary", "what you need", "reason"
	}
	if len(t.Scope) > 0 {
		scope = "- " + strings.Join(t.Scope, "\n- ")
	}
	if t.Check != "" {
		check = "`" + t.Check + "`"
	}
	md := fmt.Sprintf(format, t.ID, t.Title, taskBranch(t.ID), scope, check, strings.TrimSpace(body),
		e.reportCommands(t.Agent, t.ID, t.Attempt, "done", done),
		e.reportCommands(t.Agent, t.ID, t.Attempt, "blocked", blocked),
		e.reportCommands(t.Agent, t.ID, t.Attempt, "failed", failed))
	return os.WriteFile(t.SpecPath, []byte(md), 0o644)
}

const specKO = `# 작업 %d: %s

## 지킬 것
- 아래 "바꿔도 되는 파일" 밖은 고치지 않는다. 꼭 필요하면 보고에 이유를 적는다.
- 이 worktree(브랜치 %s)에서만 커밋한다. push, 브랜치 전환, rebase, reset --hard 는 하지 않는다.
- 끝나면 반드시 커밋한 뒤 보고 명령을 실행한다. 보고하지 않으면 작업이 끝난 것으로 보지 않는다.
- 파일은 셸 명령(sed, node -e 등)이 아니라 편집 도구로 고친다. 검사·git add·git commit·보고 명령은 묻지 않고 실행되게 허용되어 있다.

## 바꿔도 되는 파일
%s

## 완료 조건 검사
%s

## 내용
%s

## 보고
사용하는 셸의 명령 하나만 실행하세요.

끝나면(커밋 후)
%s

막히면
%s

포기하면
%s
`

const specEN = `# Task %d: %s

## Rules
- Only edit the files listed below. If you must edit another file, explain why in your report.
- Commit only in this worktree (branch %s). Do not push, switch branches, rebase or run reset --hard.
- Commit your changes before reporting completion. The task stays open until you run the report command.
- Use editing tools to change files. Do not edit files with shell commands such as sed or node -e. You may run checks, git add, git commit and the report command without asking.

## Files you may edit
%s

## Acceptance check
%s

## Instructions
%s

## Report
Run only the command for your status and shell. Write the --summary text in English.

When done (after committing)
%s

If blocked
%s

If you give up
%s
`

// readFileLimit은 파일 앞부분을 max 바이트까지 읽는다.
func readFileLimit(path string, max int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(b) > max {
		b = append(b[:max], []byte("\n…(잘림)")...)
	}
	return string(b)
}

// ---- 저장소 개요(계획 입력) ----

// Overview는 계획에 쓰는 저장소 개요와 규칙이다.
func (e *Engine) Overview() (summary, rules string) {
	return repoSummary(e.cfg.Root), repoRules(e.cfg.Root)
}

func repoSummary(root string) string {
	var b strings.Builder
	entries, _ := os.ReadDir(root)
	names := []string{}
	for _, en := range entries {
		n := en.Name()
		if n == ".git" || n == ".cera" || n == "node_modules" || strings.HasPrefix(n, ".") && en.IsDir() {
			continue
		}
		if en.IsDir() {
			n += "/"
			if sub, err := os.ReadDir(filepath.Join(root, en.Name())); err == nil {
				kids := []string{}
				for i, s := range sub {
					if i >= 15 {
						kids = append(kids, "…")
						break
					}
					k := s.Name()
					if s.IsDir() {
						k += "/"
					}
					kids = append(kids, k)
				}
				n += " (" + strings.Join(kids, ", ") + ")"
			}
		}
		names = append(names, n)
	}
	sort.Strings(names)
	b.WriteString("## 최상위 파일\n")
	for _, n := range names {
		b.WriteString("- " + n + "\n")
	}
	for _, f := range []string{"README.md", "readme.md", "README"} {
		if s := readFileLimit(filepath.Join(root, f), 3000); s != "" {
			b.WriteString("\n## README (앞부분)\n" + s + "\n")
			break
		}
	}
	return b.String()
}

func repoRules(root string) string {
	var b strings.Builder
	for _, f := range []string{"AGENTS.md", "CLAUDE.md"} {
		if s := readFileLimit(filepath.Join(root, f), 3000); s != "" {
			b.WriteString("## " + f + "\n" + s + "\n")
		}
	}
	return b.String()
}
