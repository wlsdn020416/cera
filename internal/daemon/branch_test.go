package daemon

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/engine"
	"github.com/wlsdn020416/cera/internal/gitx"
	"github.com/wlsdn020416/cera/internal/store"
)

// 실제 Git 저장소와 gitAdapter로 브랜치 고르기부터 합치기까지 본다. 작업자와 판단만 가짜다.

type branchRT struct {
	mu      sync.Mutex
	workers map[string]engine.Worker // 키 → 작업자
}

func (r *branchRT) Start(_ context.Context, s engine.StartSpec) (engine.Worker, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	w := engine.Worker{Address: s.Name, Live: true, Status: "working", Turn: 1, Labels: s.Labels}
	r.workers[s.Key] = w
	return w, nil
}
func (r *branchRT) find(ok func(string, engine.Worker) bool) (*engine.Worker, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, w := range r.workers {
		if ok(k, w) {
			return &w, nil
		}
	}
	return nil, nil
}
func (r *branchRT) FindByKey(_ context.Context, key string) (*engine.Worker, error) {
	return r.find(func(k string, _ engine.Worker) bool { return k == key })
}
func (r *branchRT) Get(_ context.Context, addr string) (*engine.Worker, error) {
	return r.find(func(_ string, w engine.Worker) bool { return w.Address == addr })
}
func (r *branchRT) Send(context.Context, string, string) (engine.SendOutcome, error) {
	return engine.SendOutcome{Delivered: "started"}, nil
}
func (r *branchRT) Tail(context.Context, string, int) (string, error) { return "", nil }
func (r *branchRT) Stop(_ context.Context, addr string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	maps.DeleteFunc(r.workers, func(_ string, w engine.Worker) bool { return w.Address == addr })
	return nil
}

type branchJudge struct{ branch string }

func (j *branchJudge) Plan(_ context.Context, goal, _, _ string) (engine.PlanDraft, error) {
	d := engine.PlanDraft{Summary: "s", Branch: j.branch}
	for _, name := range strings.Fields(goal) { // 목표의 낱말마다 그 이름의 파일을 만드는 작업
		d.Tasks = append(d.Tasks, store.NewTask{Title: name, Spec: name, Scope: []string{name}, Agent: "claude", Check: "exit 0"})
	}
	return d, nil
}
func (j *branchJudge) Review(context.Context, int64, []engine.ReviewItem) (engine.ReviewResult, error) {
	return engine.ReviewResult{Verdict: "pass"}, nil
}

type branchLab struct {
	t     *testing.T
	ctx   context.Context
	root  string
	e     *engine.Engine
	st    *store.Store
	judge *branchJudge
	rt    *branchRT
	peak  int // 동시에 일한 작업 수의 최대
}

func (l *branchLab) git(dir string, args ...string) string {
	l.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		l.t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (l *branchLab) write(dir, name, text string) {
	l.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		l.t.Fatal(err)
	}
}

func (l *branchLab) commit(dir, name, text string) string {
	l.t.Helper()
	l.write(dir, name, text)
	l.git(dir, "add", "--", name)
	l.git(dir, "commit", "-m", name)
	return l.git(dir, "rev-parse", "HEAD")
}

func (l *branchLab) engine() *engine.Engine {
	l.t.Helper()
	repo, err := gitx.Open(l.ctx, l.root)
	if err != nil {
		l.t.Fatal(err)
	}
	return engine.New(engine.DefaultConfig(l.root, "cera"), l.st, gitAdapter{repo}, l.judge, l.rt, log.New(io.Discard, "", 0), nil)
}

func newBranchLab(t *testing.T) *branchLab {
	t.Helper()
	t.Parallel()
	l := &branchLab{t: t, ctx: t.Context(), root: filepath.Join(t.TempDir(), "repo"), judge: &branchJudge{}, rt: &branchRT{workers: map[string]engine.Worker{}}}
	if err := os.Mkdir(l.root, 0o755); err != nil {
		t.Fatal(err)
	}
	l.git(l.root, "init", "-b", "main")
	for k, v := range map[string]string{"user.name": "Test", "user.email": "test@example.com", "core.autocrlf": "false", "commit.gpgsign": "false"} {
		l.git(l.root, "config", k, v)
	}
	l.commit(l.root, ".gitignore", ".cera/\n")
	l.commit(l.root, "base", "base\n")
	var err error
	if l.st, err = store.Open(filepath.Join(l.root, ".cera")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.st.Close() })
	l.e = l.engine()
	return l
}

func (l *branchLab) plan(goal string) store.Run {
	l.t.Helper()
	r, _, err := l.e.CreatePlan(l.ctx, goal)
	if err != nil {
		l.t.Fatal(err)
	}
	return r
}

// start는 run.start와 같은 순서로 부른다.
func (l *branchLab) start(id int64, c *engine.BranchChoice) (store.Run, error) {
	if _, err := l.e.AcceptOnBranch(l.ctx, id, true, c); err != nil {
		return store.Run{}, err
	}
	return l.e.StartRun(l.ctx, id)
}

func (l *branchLab) mustStart(id int64, c *engine.BranchChoice) store.Run {
	l.t.Helper()
	r, err := l.start(id, c)
	if err != nil || r.State != "running" {
		l.t.Fatalf("start %d: %+v %v", id, r, err)
	}
	return r
}

func (l *branchLab) run(id int64) store.Run {
	l.t.Helper()
	r, err := l.st.Run(l.ctx, id)
	if err != nil {
		l.t.Fatal(err)
	}
	return r
}

// finish는 실행들이 끝날 때까지 엔진을 돌리며 작업자 대신 커밋하고 보고한다.
func (l *branchLab) finish(ids ...int64) {
	l.t.Helper()
	for range 60 {
		if err := l.e.Step(l.ctx); err != nil {
			l.t.Fatal(err)
		}
		l.e.Wait()
		n, err := l.st.CountTasks(l.ctx, "dispatched", "working", "blocked")
		if err != nil {
			l.t.Fatal(err)
		}
		l.peak = max(l.peak, n)
		done := true
		for _, id := range ids {
			done = done && l.run(id).State == "done"
			tasks, err := l.st.RunTasks(l.ctx, id)
			if err != nil {
				l.t.Fatal(err)
			}
			for _, t := range tasks {
				if t.State != "working" {
					continue
				}
				l.commit(t.Worktree, t.Title, t.Title+"\n")
				if r, err := l.e.Report(l.ctx, engine.ReportInput{Task: t.ID, Status: "done", Summary: "끝"}); err != nil || !r.Accepted {
					l.t.Fatalf("report %d: %+v %v", t.ID, r, err)
				}
				break // 실행마다 한 번에 하나씩 끝내 여러 실행이 겹쳐 돌게 한다
			}
		}
		if done {
			return
		}
	}
	for _, id := range ids {
		tasks, _ := l.st.RunTasks(l.ctx, id)
		l.t.Logf("run %d %s: %+v", id, l.run(id).State, tasks)
	}
	l.t.Fatal("실행이 끝나지 않음")
}

func (l *branchLab) land(id int64, target string) {
	l.t.Helper()
	p, err := l.e.LandPreview(l.ctx, id)
	if err != nil || p.Blocked != "" || p.Target != target {
		l.t.Fatalf("preview %d: %+v %v", id, p, err)
	}
	if d, err := l.e.Land(l.ctx, id, true); err != nil || d.Target != target {
		l.t.Fatalf("land %d: %+v %v", id, d, err)
	}
}

func (l *branchLab) has(ref, file string) bool {
	return slices.Contains(strings.Fields(l.git(l.root, "ls-tree", "-r", "--name-only", ref)), file)
}

func (l *branchLab) branches() []string {
	return strings.Fields(l.git(l.root, "for-each-ref", "--format=%(refname:lstrip=2)", "refs/heads/"))
}

// userState는 사용자 폴더의 HEAD, 커밋, 인덱스, 커밋하지 않은 파일이다.
func (l *branchLab) userState() string {
	l.t.Helper()
	b, err := os.ReadFile(filepath.Join(l.root, "base"))
	if err != nil {
		l.t.Fatal(err)
	}
	head, _ := os.ReadFile(filepath.Join(l.root, ".git", "HEAD"))
	return string(head) + l.git(l.root, "rev-parse", "HEAD") + "\n" + l.git(l.root, "ls-files", "-s") + "\n" + l.git(l.root, "status", "--porcelain") + "\n" + string(b)
}

func wantBranchErr(t *testing.T, err error, what string) {
	t.Helper()
	var bad *engine.BranchError
	if !errors.As(err, &bad) {
		t.Fatalf("%s: BranchError가 아님: %v", what, err)
	}
}

func TestRunOnNewAndExistingBranch(t *testing.T) {
	for _, mode := range []string{engine.BranchNew, engine.BranchExisting} {
		t.Run(mode, func(t *testing.T) {
			l := newBranchLab(t)
			want := l.git(l.root, "rev-parse", "main")
			if mode == engine.BranchExisting { // main과 다른 커밋을 가진, 체크아웃하지 않은 브랜치
				l.git(l.root, "switch", "-c", "feat/coupon")
				want = l.commit(l.root, "only-there", "x\n")
				l.git(l.root, "switch", "main")
			}
			// 스테이징한 변경, 하지 않은 변경, 추적하지 않는 파일
			l.write(l.root, "staged", "s\n")
			l.git(l.root, "add", "staged")
			l.write(l.root, "base", "고치는 중\n")
			l.write(l.root, "memo", "m\n")
			before := l.userState()

			r := l.plan("a.txt")
			if mode == engine.BranchNew && slices.Contains(l.branches(), "feat/coupon") {
				t.Fatal("계획만으로 브랜치를 만들었다")
			}
			c := &engine.BranchChoice{Mode: mode, Name: "feat/coupon", Current: "main"}
			got := l.mustStart(r.ID, c)
			if got.BaseBranch != "feat/coupon" || got.BaseCommit != want {
				t.Fatalf("%+v, want base %s", got, want)
			}
			if name, open := l.e.Heads(l.ctx).Target(got); name != "feat/coupon" || open {
				t.Fatalf("target %s %v", name, open)
			}
			l.finish(r.ID)
			l.land(r.ID, "feat/coupon")
			if !l.has("feat/coupon", "a.txt") || l.has("main", "a.txt") {
				t.Fatal("고른 브랜치에만 합쳐야 한다")
			}
			if after := l.userState(); after != before {
				t.Fatalf("사용자 폴더가 바뀌었다:\n%s\n---\n%s", before, after)
			}
			if b := l.branches(); !slices.Equal(b, []string{"feat/coupon", "main"}) {
				t.Fatalf("정리 뒤 브랜치: %v", b)
			}
		})
	}
}

func TestParallelRunsOnBranches(t *testing.T) {
	l := newBranchLab(t)
	l.git(l.root, "branch", "dev")
	a, b, c := l.plan("a1 a2 a3"), l.plan("b1 b2 b3"), l.plan("c1")
	l.mustStart(a.ID, &engine.BranchChoice{Mode: engine.BranchNew, Name: "feat/a"})
	l.mustStart(b.ID, &engine.BranchChoice{Mode: engine.BranchExisting, Name: "dev"})
	l.mustStart(c.ID, &engine.BranchChoice{Mode: engine.BranchExisting, Name: "dev"})
	l.finish(a.ID, b.ID, c.ID)
	if l.peak != 2 { // 기본 동시 작업 수
		t.Fatalf("동시 작업 수 %d", l.peak)
	}
	l.land(a.ID, "feat/a")
	l.land(b.ID, "dev")
	l.land(c.ID, "dev") // 같은 브랜치에 차례로(병합 커밋)
	for ref, want := range map[string]string{"feat/a": "a1 a2 a3", "dev": "b1 b2 b3 c1", "main": ""} {
		for _, f := range strings.Fields("a1 a2 a3 b1 b2 b3 c1") {
			if got := l.has(ref, f); got != slices.Contains(strings.Fields(want), f) {
				t.Errorf("%s에 %s: %v", ref, f, got)
			}
		}
	}
}

func TestRejectedBranchKeepsDraft(t *testing.T) {
	l := newBranchLab(t)
	l.git(l.root, "branch", "feat/coupon")
	l.git(l.root, "branch", "gone")
	r := l.plan("a.txt")
	l.git(l.root, "branch", "-D", "gone")
	before := l.branches()
	n, x, cur := engine.BranchNew, engine.BranchExisting, engine.BranchCurrent
	for _, c := range []engine.BranchChoice{
		{Mode: n}, {Mode: n, Name: "a b"}, {Mode: n, Name: "-d"}, {Mode: n, Name: "--force"}, {Mode: n, Name: "a..b"}, {Mode: n, Name: "@{-1}"},
		{Mode: n, Name: "HEAD"}, {Mode: n, Name: "x.lock"}, {Mode: n, Name: "cera/x"}, {Mode: n, Name: "Cera/x"}, {Mode: n, Name: "cera"},
		{Mode: n, Name: "feat/coupon"}, {Mode: n, Name: "Feat/Coupon"}, {Mode: n, Name: "feat"}, {Mode: n, Name: "main/x"},
		{Mode: n, Name: "ok", Current: "gone"},
		{Mode: x}, {Mode: x, Name: "gone"}, {Mode: x, Name: "MAIN"}, {Mode: x, Name: "cera/run-1"}, {Mode: x, Name: "HEAD"},
		{Mode: cur, Current: "gone"}, {Mode: "other", Name: "main"},
	} {
		_, err := l.start(r.ID, &c)
		wantBranchErr(t, err, c.Mode+" "+c.Name)
	}
	if got := l.run(r.ID); got.State != "draft" || got.BaseBranch != "" || !slices.Equal(l.branches(), before) {
		t.Fatalf("%+v %v", got, l.branches())
	}
	l.mustStart(r.ID, &engine.BranchChoice{Mode: n, Name: " 기능/쿠폰 "}) // 다시 고를 수 있다
	if got := l.run(r.ID).BaseBranch; got != "기능/쿠폰" {
		t.Fatal(got)
	}
}

func TestBranchIsFixedAfterStart(t *testing.T) {
	l := newBranchLab(t)
	mainSHA := l.git(l.root, "rev-parse", "main")
	r := l.plan("a.txt")
	c := &engine.BranchChoice{Mode: engine.BranchNew, Name: "feat/x", Current: "main"}
	// 화면을 본 뒤 체크아웃이 바뀌어도 보여 준 브랜치에서 시작한다.
	l.git(l.root, "switch", "-c", "elsewhere")
	l.commit(l.root, "later", "x\n")
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs { // 같은 요청이 겹쳐 와도 하나만 시작한다
		wg.Go(func() { _, errs[i] = l.start(r.ID, c) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	if got := l.run(r.ID); got.BaseCommit != mainSHA || got.BaseBranch != "feat/x" {
		t.Fatalf("%+v", got)
	}
	if b := l.branches(); !slices.Equal(b, []string{"cera/run-1", "elsewhere", "feat/x", "main"}) {
		t.Fatal(b)
	}
	other := &engine.BranchChoice{Mode: engine.BranchExisting, Name: "main"}
	_, err := l.start(r.ID, other)
	wantBranchErr(t, err, "실행 중 변경")
	if _, err := l.e.StopRun(l.ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	_, err = l.start(r.ID, other)
	wantBranchErr(t, err, "멈춘 뒤 변경")
	if got := l.mustStart(r.ID, nil); got.BaseBranch != "feat/x" || got.BaseCommit != mainSHA {
		t.Fatalf("%+v", got)
	}
}

func TestBranchCleanupAndRecovery(t *testing.T) {
	l := newBranchLab(t)
	l.judge.branch = "feat/x"
	r := l.plan("a.txt")
	c := &engine.BranchChoice{Mode: engine.BranchNew, Name: "feat/x"}
	db, err := sql.Open("sqlite", filepath.Join(l.root, ".cera", "cera.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER broken BEFORE UPDATE OF state ON runs BEGIN SELECT RAISE(ABORT, 'broken'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := l.start(r.ID, c); err == nil || !strings.Contains(err.Error(), "broken") {
		t.Fatal(err)
	}
	if b := l.branches(); !slices.Equal(b, []string{"main"}) || l.run(r.ID).State != "draft" {
		t.Fatalf("확정 실패 뒤: %v", b)
	}
	if _, err := db.Exec(`DROP TRIGGER broken`); err != nil {
		t.Fatal(err)
	}

	// 브랜치를 만든 직후 데몬이 꺼진 경우: 같은 이름을 다시 제안하고 이어서 시작한다.
	g := l.git
	mark := func() {
		repo, err := gitx.Open(l.ctx, l.root)
		if err != nil {
			t.Fatal(err)
		}
		if err := repo.CreateBranch(l.ctx, "feat/x", g(l.root, "rev-parse", "main"), engine.BranchMark(r)); err != nil {
			t.Fatal(err)
		}
	}
	mark()
	if v, err := l.e.Branches(l.ctx, r.ID); err != nil || v.Suggested != "feat/x" {
		t.Fatalf("%+v %v", v, err)
	}
	// 사용자가 그 브랜치에 커밋했으면 더는 우리 것이 아니다.
	moved := g(l.root, "commit-tree", "main^{tree}", "-p", "main", "-m", "user")
	g(l.root, "update-ref", "refs/heads/feat/x", moved)
	_, err = l.start(r.ID, c)
	wantBranchErr(t, err, "사용자가 쓰는 브랜치")
	if g(l.root, "rev-parse", "feat/x") != moved {
		t.Fatal("사용자의 커밋을 잃었다")
	}
	g(l.root, "branch", "-D", "feat/x")
	mark()

	// 확정한 직후 꺼진 경우: 새 데몬의 엔진이 이어서 시작한다.
	if _, err := l.e.AcceptOnBranch(l.ctx, r.ID, false, c); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(l.ctx)
	next, done := l.engine(), make(chan struct{})
	next.Hold()
	go func() { defer close(done); next.Loop(ctx) }()
	for end := time.Now().Add(20 * time.Second); l.run(r.ID).State != "running"; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("이어서 시작하지 않음")
		}
	}
	stop()
	<-done

	// 확정한 뒤 시작하기 전에 브랜치가 없어지면 초안으로 돌아간다.
	r2 := l.plan("b.txt")
	if _, err := l.e.AcceptOnBranch(l.ctx, r2.ID, false, &engine.BranchChoice{Mode: engine.BranchNew, Name: "tmp"}); err != nil {
		t.Fatal(err)
	}
	g(l.root, "branch", "-D", "tmp")
	_, err = l.e.StartRun(l.ctx, r2.ID)
	wantBranchErr(t, err, "시작 전에 없어진 브랜치")
	if got := l.run(r2.ID); got.State != "draft" || got.BaseBranch != "" || got.BaseCommit != "" {
		t.Fatalf("%+v", got)
	}
}

func TestRunWithoutBranchChoice(t *testing.T) {
	l := newBranchLab(t)
	r := l.plan("a.txt")
	if got := l.mustStart(r.ID, nil); got.BaseBranch != "main" {
		t.Fatalf("%+v", got)
	}
	l.finish(r.ID)
	if name, open := l.e.Heads(l.ctx).Target(l.run(r.ID)); name != "main" || !open {
		t.Fatalf("target %s %v", name, open)
	}
	l.land(r.ID, "main")
	if _, err := os.Stat(filepath.Join(l.root, "a.txt")); err != nil {
		t.Fatal("체크아웃된 브랜치는 파일도 바뀌어야 한다")
	}

	l.git(l.root, "checkout", "--detach")
	v, err := l.e.Branches(l.ctx, 0)
	if err != nil || !v.Detached || v.Current != "" || v.Commit != l.git(l.root, "rev-parse", "HEAD") {
		t.Fatalf("%+v %v", v, err)
	}
	plain, fresh, old := l.plan("b.txt"), l.plan("c.txt"), l.plan("d.txt")
	if got := l.mustStart(plain.ID, &engine.BranchChoice{Mode: engine.BranchCurrent}); got.BaseBranch != "" || got.BaseCommit != v.Commit {
		t.Fatalf("분리된 HEAD: %+v", got)
	}
	if got := l.mustStart(fresh.ID, &engine.BranchChoice{Mode: engine.BranchNew, Name: "feat/c"}); got.BaseCommit != v.Commit {
		t.Fatalf("%+v", got)
	}
	l.mustStart(old.ID, &engine.BranchChoice{Mode: engine.BranchExisting, Name: "main"})
	l.finish(plain.ID, fresh.ID, old.ID)
	if p, err := l.e.LandPreview(l.ctx, plain.ID); err != nil || p.Target != "" || p.Blocked == "" {
		t.Fatalf("%+v %v", p, err)
	}
	l.land(fresh.ID, "feat/c")
	l.git(l.root, "branch", "-m", "main", "renamed")
	if p, err := l.e.LandPreview(l.ctx, old.ID); err != nil || !strings.Contains(p.Blocked, "main") {
		t.Fatalf("없어진 대상: %+v %v", p, err)
	}
	if _, err := l.e.Land(l.ctx, old.ID, true); err == nil {
		t.Fatal("없어진 브랜치에 합쳤다")
	}
}

func TestBranchListAndSuggestion(t *testing.T) {
	l := newBranchLab(t)
	l.git(l.root, "branch", "cera/t9")
	l.git(l.root, "tag", "main", "HEAD") // 같은 이름의 태그가 있어도 브랜치 이름은 그대로다
	l.judge.branch = "feat/coupon"
	r := l.plan("a.txt")
	suggest := func(id int64, want string) {
		t.Helper()
		if v, err := l.e.Branches(l.ctx, id); err != nil || v.Suggested != want {
			t.Fatalf("제안 %q, want %q (%v)", v.Suggested, want, err)
		}
	}
	suggest(r.ID, "feat/coupon")
	l.git(l.root, "branch", "feat/coupon", "HEAD")
	suggest(r.ID, "feat/coupon-2")
	l.git(l.root, "branch", "feat/coupon-2", "HEAD")
	suggest(r.ID, "feat/coupon-3")
	for _, bad := range []string{"", "쿠폰", "a b", "cera/x", "-x", "a..b", "main/sub"} {
		l.judge.branch = bad
		r = l.plan("a.txt")
		suggest(r.ID, fmt.Sprintf("work/run-%d", r.ID))
	}
	v, err := l.e.Branches(l.ctx, 0)
	if err != nil || v.Current != "main" || v.Detached || v.Suggested != "" || len(v.Branches) != 3 {
		t.Fatalf("%+v %v", v, err)
	}
	for _, b := range v.Branches {
		if strings.HasPrefix(b.Name, "cera/") || b.CheckedOut != (b.Name == "main") {
			t.Fatalf("%+v", b)
		}
	}
}

func TestBranchRPC(t *testing.T) {
	c, root, st, _ := planClient(t)
	l := &branchLab{t: t, ctx: t.Context(), root: root}
	path := func(int64) string { return filepath.Join(st.Dir, "x.md") }
	r, _, err := st.CreateRun(l.ctx, "g", "", root, []store.NewTask{{Title: "a"}}, path)
	if err != nil {
		t.Fatal(err)
	}
	var v RunView
	for _, b := range []map[string]any{{"mode": "new", "name": " "}, {"mode": "existing", "name": "cera/run-1"}, {}} {
		err := c.Call(l.ctx, "run.start", map[string]any{"project": root, "run": r.ID, "branch": b}, &v)
		if !api.IsKind(err, "bad_branch") {
			t.Fatalf("%v: %v", b, err)
		}
	}
	if got := l.runOf(st, r.ID); got.State != "draft" {
		t.Fatal(got.State)
	}
}

func (l *branchLab) runOf(st *store.Store, id int64) store.Run { l.st = st; return l.run(id) }
