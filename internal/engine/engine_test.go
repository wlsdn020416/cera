package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wlsdn020416/cera/internal/claudeinv"
	"github.com/wlsdn020416/cera/internal/store"
)

// ---- 가짜 바깥 세계 ----

type fakeRT struct {
	mu      sync.Mutex
	started []StartSpec
	byKey   map[string]Worker
	sent    []string
	stopped []string
	n       int
}

func (f *fakeRT) Start(ctx context.Context, s StartSpec) (Worker, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	w := Worker{Address: fmt.Sprintf("t%d", f.n), Live: true, Labels: s.Labels}
	f.started = append(f.started, s)
	if f.byKey == nil {
		f.byKey = map[string]Worker{}
	}
	f.byKey[s.Key] = w
	return w, nil
}
func (f *fakeRT) FindByKey(ctx context.Context, key string) (*Worker, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if w, ok := f.byKey[key]; ok {
		return &w, nil
	}
	return nil, nil
}
func (f *fakeRT) Send(ctx context.Context, addr, text string) (SendOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, addr+": "+text)
	return SendOutcome{Delivered: "started", Turn: 2}, nil
}
func (f *fakeRT) Get(ctx context.Context, addr string) (*Worker, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, w := range f.byKey {
		if w.Address == addr {
			return &w, nil
		}
	}
	return nil, nil
}
func (f *fakeRT) Stop(ctx context.Context, addr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, addr)
	return nil
}
func (f *fakeRT) Tail(ctx context.Context, addr string, n int) (string, error) { return "", nil }

type fakeGit struct {
	mu       sync.Mutex
	commits  map[string][]string // branch → commits
	dirty    map[string][]string
	changed  map[string][]string
	merged   []string
	conflict map[string]bool
	branches map[string]string
}

func newFakeGit() *fakeGit {
	return &fakeGit{commits: map[string][]string{}, dirty: map[string][]string{}, changed: map[string][]string{}, conflict: map[string]bool{}, branches: map[string]string{}}
}
func (g *fakeGit) Head(ctx context.Context, ref string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if cs := g.commits[ref]; len(cs) > 0 {
		return cs[len(cs)-1], nil
	}
	return "base0", nil
}
func (g *fakeGit) CheckWorktree(ctx context.Context, path, sha string) error         { return nil }
func (g *fakeGit) RemoveWorktree(ctx context.Context, path string, force bool) error { return nil }
func (g *fakeGit) EnsureBranch(ctx context.Context, name, from string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.branches[name]; !ok {
		g.branches[name] = from
	}
	return nil
}
func (g *fakeGit) EnsureWorktree(ctx context.Context, path, branch string) error { return nil }
func (g *fakeGit) Dirty(ctx context.Context, path string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.dirty[path], nil
}
func (g *fakeGit) Commits(ctx context.Context, base, branch string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, cs := range g.commits {
		for i, c := range cs {
			if c == branch {
				return cs[:i+1], nil
			}
		}
	}
	return g.commits[branch], nil
}
func (g *fakeGit) ChangedFiles(ctx context.Context, base, branch string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.changed[branch], nil
}
func (g *fakeGit) DiffStat(ctx context.Context, base, branch string) (string, error) {
	return " a.go | 1 +", nil
}
func (g *fakeGit) Diff(ctx context.Context, base, branch string, max int) (string, bool, error) {
	return "+x", false, nil
}
func (g *fakeGit) OutOfScope(files, globs []string) []string {
	if len(globs) == 0 {
		return nil
	}
	var out []string
	for _, f := range files {
		ok := false
		for _, gl := range globs {
			if strings.HasPrefix(f, strings.TrimSuffix(gl, "**")) {
				ok = true
			}
		}
		if !ok {
			out = append(out, f)
		}
	}
	return out
}
func (g *fakeGit) Merge(ctx context.Context, wt, target, branch, msg string) (MergeOutcome, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.conflict[branch] {
		return MergeOutcome{Conflict: true, Files: []string{"a.go"}}, nil
	}
	g.merged = append(g.merged, branch)
	return MergeOutcome{Commit: "m-" + branch}, nil
}

type fakeJudge struct {
	plan    PlanDraft
	reviews int
	mu      sync.Mutex
}

func (j *fakeJudge) Plan(ctx context.Context, goal, sum, rules string) (PlanDraft, error) {
	return j.plan, nil
}
func (j *fakeJudge) Review(ctx context.Context, runID int64, items []ReviewItem) (ReviewResult, error) {
	j.mu.Lock()
	j.reviews++
	j.mu.Unlock()
	return ReviewResult{Verdict: "concerns", Findings: []Finding{{TaskID: items[0].TaskID, File: "a.go", Line: 1, Severity: "low", Reason: "x"}}}, nil
}

type harness struct {
	t   *testing.T
	ctx context.Context
	e   *Engine
	st  *store.Store
	rt  *fakeRT
	git *fakeGit
	j   *fakeJudge
}

func newHarness(t *testing.T, tasks []store.NewTask) *harness {
	root := t.TempDir()
	st, err := store.Open(root + "/.cera")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h := &harness{t: t, ctx: context.Background(), st: st, rt: &fakeRT{}, git: newFakeGit(), j: &fakeJudge{plan: PlanDraft{Summary: "s", Tasks: tasks}}}
	cfg := DefaultConfig(root, "cera")
	cfg.StartTimeoutSec = 0
	h.e = New(cfg, st, h.git, h.j, h.rt, log.New(io.Discard, "", 0), nil)
	h.e.runChecks = func(ctx context.Context, dir, line string, timeout time.Duration) (string, bool, error) {
		return "ran " + line, !strings.Contains(line, "fail"), nil
	}
	return h
}

func (h *harness) step() {
	h.t.Helper()
	if err := h.e.Step(h.ctx); err != nil {
		h.t.Fatal(err)
	}
	h.e.Wait()
}

func (h *harness) state(id int64) store.TaskRow {
	h.t.Helper()
	t, err := h.st.Task(h.ctx, id)
	if err != nil {
		h.t.Fatal(err)
	}
	return t
}

func (h *harness) want(id int64, state string) store.TaskRow {
	h.t.Helper()
	t := h.state(id)
	if t.State != state {
		h.t.Fatalf("task %d state = %s (note %q), want %s", id, t.State, t.Note, state)
	}
	return t
}

func (h *harness) report(id int64, status string) ReportResult {
	h.t.Helper()
	r, err := h.e.Report(h.ctx, ReportInput{Task: id, Attempt: new(h.state(id).Attempt), Status: status, Summary: "끝"})
	if err != nil {
		h.t.Fatal(err)
	}
	return r
}

func TestFullRunTwoTasksWithDependency(t *testing.T) {
	h := newHarness(t, []store.NewTask{
		{Title: "API", Spec: "a", Scope: []string{"api/**"}, Agent: "codex", Check: "go test ./api"},
		{Title: "UI", Spec: "b", DependsOn: []int{1}, Agent: "claude"},
	})
	run, tasks, err := h.e.CreatePlan(h.ctx, "로그인")
	if err != nil {
		t.Fatal(err)
	}
	a, b := tasks[0].ID, tasks[1].ID
	if tasks[1].DependsOn[0] != a {
		t.Fatalf("deps = %v", tasks[1].DependsOn)
	}
	if _, err := h.e.StartRun(h.ctx, run.ID); err == nil {
		t.Fatal("start before accept must fail")
	}
	h.e.AcceptPlan(h.ctx, run.ID)
	if _, err := h.e.StartRun(h.ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	h.step()
	ta := h.want(a, StDispatched)
	h.want(b, StPlanned)
	if len(h.rt.started) != 1 || h.rt.started[0].Argv[0] != "codex" || ta.Terminal != "t1" {
		t.Fatalf("started = %+v, task %+v", h.rt.started, ta)
	}
	// 같은 단계를 다시 돌려도 두 번 띄우지 않는다.
	h.step()
	if len(h.rt.started) != 1 {
		t.Fatalf("dispatched twice: %d", len(h.rt.started))
	}

	h.e.OnWorker(h.ctx, Worker{Address: "t1", Live: true, Status: "working", Labels: map[string]string{"cera.task": fmt.Sprint(a)}})
	h.want(a, StWorking)

	// 커밋이 없으면 거절.
	if r := h.report(a, "done"); r.Accepted || !strings.Contains(r.Message, "커밋이 없습니다") {
		t.Fatalf("report without commit = %+v", r)
	}
	h.git.commits["cera/t"+fmt.Sprint(a)] = []string{"c1"}
	h.git.changed["c1"] = []string{"api/x.go", "README.md"}
	r := h.report(a, "done")
	if !r.Accepted || len(r.OutScope) != 1 || r.OutScope[0] != "README.md" {
		t.Fatalf("report = %+v", r)
	}
	if r2 := h.report(a, "done"); !r2.Duplicate {
		t.Fatalf("second report = %+v", r2)
	}
	h.step() // 검사 → tested
	h.step() // 묶음 리뷰 → waiting_user
	h.want(a, StWaitingUser)
	if h.j.reviews != 1 {
		t.Fatalf("reviews = %d", h.j.reviews)
	}

	if _, err := h.e.Decide(h.ctx, a, true, "", "k1"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.e.Decide(h.ctx, a, true, "", "k1"); err != nil { // 같은 키는 한 번
		t.Fatal(err)
	}
	h.step() // 병합
	h.want(a, StMerged)
	h.step() // B가 준비되고 배정됨
	tb := h.want(b, StDispatched)
	if h.rt.started[1].Argv[0] != "claude" || !contains(h.rt.started[1].Argv, "--session-id") || tb.SessionID == "" {
		t.Fatalf("claude argv = %v", h.rt.started[1].Argv)
	}
	h.e.OnWorker(h.ctx, Worker{Address: tb.Terminal, Live: true, Turn: 1, Labels: map[string]string{"cera.task": fmt.Sprint(b)}})
	h.want(b, StWorking)
	h.git.commits["cera/t"+fmt.Sprint(b)] = []string{"c2"}
	h.report(b, "done")
	h.step()
	h.step()
	h.want(b, StWaitingUser)
	h.e.Decide(h.ctx, b, true, "", "k2")
	h.step()
	h.want(b, StMerged)
	h.step()
	if got, _ := h.st.Run(h.ctx, run.ID); got.State != "done" {
		t.Fatalf("run state = %s", got.State)
	}
	if len(h.rt.stopped) != 2 {
		t.Fatalf("workers stopped after merge = %v", h.rt.stopped)
	}
	if len(h.git.merged) != 2 {
		t.Fatalf("merged = %v", h.git.merged)
	}
}

func TestCheckFailureSendsBackThenFails(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Title: "x", Spec: "x", Agent: "codex", Check: "fail please"}})
	h.e.cfg.MaxAttempts = 2
	run, tasks, _ := h.e.CreatePlan(h.ctx, "g")
	id := tasks[0].ID
	h.e.AcceptPlan(h.ctx, run.ID)
	h.e.StartRun(h.ctx, run.ID)
	h.step()
	h.git.commits["cera/t"+fmt.Sprint(id)] = []string{"c1"}
	h.report(id, "done")
	h.step()
	tk := h.want(id, StWorking)
	if tk.Attempt != 1 || len(h.rt.sent) != 1 || !strings.Contains(h.rt.sent[0], "검사가 실패") {
		t.Fatalf("attempt %d sent %v", tk.Attempt, h.rt.sent)
	}
	// 오래된 시도의 보고는 거절.
	old := 0
	if r, _ := h.e.Report(h.ctx, ReportInput{Task: id, Attempt: &old, Status: "done", Summary: "x"}); r.Accepted {
		t.Fatal("stale attempt accepted")
	}
	h.report(id, "done")
	h.step()
	h.want(id, StFailed)
}

func TestBlockedAndRejectAndDirty(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Title: "x", Spec: "x", Agent: "claude"}})
	run, tasks, _ := h.e.CreatePlan(h.ctx, "g")
	id := tasks[0].ID
	h.e.AcceptPlan(h.ctx, run.ID)
	h.e.StartRun(h.ctx, run.ID)
	h.step()
	tk := h.state(id)
	lbl := map[string]string{"cera.task": fmt.Sprint(id)}
	h.e.OnWorker(h.ctx, Worker{Address: tk.Terminal, Live: true, Status: "blocked", Kind: "permission", Labels: lbl})
	if got := h.want(id, StBlocked); !strings.Contains(got.Note, "승인") {
		t.Fatalf("note = %q", got.Note)
	}
	h.e.OnWorker(h.ctx, Worker{Address: tk.Terminal, Live: true, Status: "working", Labels: lbl})
	h.want(id, StWorking)
	h.git.commits["cera/t"+fmt.Sprint(id)] = []string{"c1"}
	h.git.dirty[tk.Worktree] = []string{"a.go"}
	if r := h.report(id, "done"); r.Accepted {
		t.Fatal("dirty worktree accepted")
	}
	h.git.dirty[tk.Worktree] = nil
	h.report(id, "done")
	h.step()
	h.step()
	h.want(id, StWaitingUser)
	if _, err := h.e.Decide(h.ctx, id, false, "변수 이름 고쳐 주세요", "r1"); err != nil {
		t.Fatal(err)
	}
	got := h.want(id, StWorking)
	if got.Attempt != 1 || len(h.rt.sent) != 1 || !strings.Contains(h.rt.sent[0], "반려") || !strings.Contains(h.rt.sent[0], "\ncera report 1 --attempt 1 --status done") {
		t.Fatalf("attempt %d sent %v", got.Attempt, h.rt.sent)
	}
	// 사람 프롬프트: 같은 키는 한 번만.
	r1, _ := h.e.Send(h.ctx, id, "hi", "u1")
	r2, _ := h.e.Send(h.ctx, id, "hi", "u1")
	if r1.Delivered != "started" || r2.Delivered != "duplicate" || len(h.rt.sent) != 2 {
		t.Fatalf("send %v %v %v", r1, r2, h.rt.sent)
	}
	// 작업자 터미널이 끝나면 failed.
	h.e.OnWorker(h.ctx, Worker{Address: got.Terminal, Live: false, Labels: lbl})
	h.want(id, StFailed)
}

func TestMergeConflict(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Title: "x", Spec: "x", Agent: "codex"}})
	run, tasks, _ := h.e.CreatePlan(h.ctx, "g")
	id := tasks[0].ID
	h.e.AcceptPlan(h.ctx, run.ID)
	h.e.StartRun(h.ctx, run.ID)
	h.step()
	h.git.commits["cera/t"+fmt.Sprint(id)] = []string{"c1"}
	h.git.conflict["c1"] = true
	h.report(id, "done")
	h.step()
	h.step()
	h.e.Decide(h.ctx, id, true, "", "")
	h.step()
	if got := h.want(id, StConflict); !strings.Contains(got.Note, "a.go") {
		t.Fatalf("note = %q", got.Note)
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// Claude 실행 명령: 값을 여러 개 받는 --add-dir 뒤에 곧바로 첫 지시가 오면 폴더로 먹힌다.
func TestClaudeArgvKeepsFirstMessageLast(t *testing.T) {
	e := &Engine{cfg: DefaultConfig(t.TempDir(), "cera")}
	argv, sid, err := e.agentArgv(store.TaskRow{Agent: "claude", SpecPath: "/p/.cera/tasks/1.md"}, "ko")
	if err != nil || sid == "" {
		t.Fatalf("sid=%q err=%v", sid, err)
	}
	n := len(argv)
	if argv[n-3] != "--session-id" || argv[n-2] != sid {
		t.Fatalf("an option without variadic values must come right before the first message: %q", argv)
	}
	joined := strings.Join(argv, "\n")
	for _, want := range []string{"Bash(git commit *)", "PowerShell(git add *)", "Bash(cera report *)", "PowerShell(cera report *)", "--settings"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing allow rule %s in %q", want, argv)
		}
	}
	for i, a := range argv {
		if a == "--add-dir" && (i+2 >= n || argv[i+2] == argv[n-1]) {
			t.Fatalf("--add-dir is directly followed by the first message: %q", argv)
		}
	}
}

func TestRetryFailedTask(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Title: "x", Spec: "x", Agent: "codex", Check: "fail please"}})
	h.e.cfg.MaxAttempts = 1
	run, tasks, _ := h.e.CreatePlan(h.ctx, "g")
	id := tasks[0].ID
	h.e.AcceptPlan(h.ctx, run.ID)
	h.e.StartRun(h.ctx, run.ID)
	h.step()
	h.git.commits["cera/t"+fmt.Sprint(id)] = []string{"c1"}
	h.report(id, "done")
	h.step()
	failed := h.want(id, StFailed)
	if _, err := h.e.Retry(h.ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	if len(h.rt.stopped) != 1 || h.rt.stopped[0] != failed.Terminal {
		t.Fatalf("old worker not stopped: %v", h.rt.stopped)
	}
	h.step()
	tk := h.want(id, StDispatched)
	if tk.Attempt != failed.Attempt+1 || len(h.rt.started) != 2 || tk.Terminal == failed.Terminal {
		t.Fatalf("retry did not start a new worker: attempt %d started %d term %s", tk.Attempt, len(h.rt.started), tk.Terminal)
	}
	if _, err := h.e.Retry(h.ctx, id, ""); err == nil {
		t.Fatal("retry of a working task must fail")
	}
}

func TestSizeEscalationAndModelArgs(t *testing.T) {
	e := &Engine{cfg: DefaultConfig(t.TempDir(), "cera")}
	cases := []struct {
		size    string
		attempt int
		want    string
	}{{"small", 0, "small"}, {"small", 1, "medium"}, {"small", 5, "large"}, {"", 0, "medium"}, {"weird", 1, "large"}, {"large", 2, "large"}}
	for _, c := range cases {
		if got := EffectiveSize(store.TaskRow{Size: c.size, Attempt: c.attempt}); got != c.want {
			t.Errorf("size %q attempt %d = %s, want %s", c.size, c.attempt, got, c.want)
		}
	}
	argv, _, err := e.agentArgv(store.TaskRow{Agent: "claude", Size: "small", SpecPath: "/p/.cera/tasks/1.md"}, "ko")
	if err != nil || argv[3] != "--model" || argv[4] != "haiku" {
		t.Fatalf("claude small argv = %q (err %v)", argv, err)
	}
	if l := e.modelLabel(store.TaskRow{Agent: "claude", Size: "small", Attempt: 1}); l != "medium · sonnet" {
		t.Fatalf("label = %q", l)
	}
	if l := e.modelLabel(store.TaskRow{Agent: "codex", Size: "large"}); l != "large · 추론 high" {
		t.Fatalf("codex label = %q", l)
	}
}

func TestClaudeAllowedSplitsChainedCheck(t *testing.T) {
	rules := strings.Join(claudeAllowed("node test.js && node stats.test.js", "cera"), "\n")
	for _, want := range []string{"Bash(node test.js)", "PowerShell(node stats.test.js)", "Bash(node test.js && node stats.test.js)"} {
		if !strings.Contains(rules, want) {
			t.Fatalf("missing %s in\n%s", want, rules)
		}
	}
}

func TestClaudeWorkerArgsDiet(t *testing.T) {
	inv := claudeinv.Inventory{
		Skills:  []claudeinv.Skill{{Name: "herdr"}, {Name: "anthropic-skills:docx"}},
		Plugins: []claudeinv.Plugin{{ID: "a@m"}, {ID: "b@m"}},
		MCP:     []claudeinv.MCPServer{{Name: "fs", Config: json.RawMessage(`{"command":"x"}`)}, {Name: "gh", Config: json.RawMessage(`{"command":"y"}`)}},
	}
	// 기본값: 모두 끔.
	args, s := claudeWorkerArgs(WorkerSettings{}, inv, "")
	var set map[string]any
	if err := json.Unmarshal([]byte(s), &set); err != nil {
		t.Fatal(err)
	}
	ov := set["skillOverrides"].(map[string]any)
	if ov["herdr"] != "off" || ov["anthropic-skills:docx"] != "off" || set["disableBundledSkills"] != true || set["disableClaudeAiConnectors"] != true {
		t.Fatalf("settings = %s", s)
	}
	if pl := set["enabledPlugins"].(map[string]any); pl["a@m"] != false || pl["b@m"] != false {
		t.Fatalf("plugins = %v", pl)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, `--strict-mcp-config --mcp-config {"mcpServers":{}}`) || !strings.Contains(joined, "--tools Read,Edit,Write,Bash,PowerShell,Glob,Grep") || strings.Contains(joined, "Skill") {
		t.Fatalf("args = %s", joined)
	}
	// 일부 켬: herdr 스킬, a 플러그인, fs 서버, 커넥터 Docs만.
	ws := WorkerSettings{Skills: []string{"herdr"}, Plugins: []string{"a@m"}, MCP: []string{"fs", "claude.ai Docs"}, KnownConnectors: []string{"claude.ai Docs", "claude.ai Play"}}
	ws.Allow = []string{"PowerShell(npx tsc:*)"}
	args, s = claudeWorkerArgs(ws, inv, "")
	if !strings.Contains(s, `"permissions":{"allow":["PowerShell(npx tsc:*)"]}`) {
		t.Fatalf("settings = %s", s)
	}
	joined = strings.Join(args, " ")
	if strings.Contains(s, `"herdr":"off"`) || !strings.Contains(s, `"a@m":true`) || !strings.Contains(s, `"disableClaudeAiConnectors":false`) {
		t.Fatalf("settings = %s", s)
	}
	if !strings.Contains(joined, `{"mcpServers":{"fs":{"command":"x"}}}`) || !strings.Contains(joined, "--disallowedTools mcp__claude_ai_Play__*") || !strings.Contains(joined, ",Skill") {
		t.Fatalf("args = %s", joined)
	}
	if got := strings.Join(withPermissionMode([]string{"claude", "--permission-mode", "acceptEdits"}, "auto"), " "); got != "claude --permission-mode auto" {
		t.Fatalf("mode = %s", got)
	}
}
