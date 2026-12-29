package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wlsdn020416/cera/internal/store"
)

func (h *harness) start() store.Run {
	h.t.Helper()
	r, _, err := h.e.CreatePlan(h.ctx, "g")
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.e.AcceptPlan(h.ctx, r.ID); err != nil {
		h.t.Fatal(err)
	}
	run, err := h.e.StartRun(h.ctx, r.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	h.step()
	return run
}

type flakyRuntime struct {
	*fakeRT
	failures  int
	sendError bool
}

func (f *flakyRuntime) FindByKey(ctx context.Context, key string) (*Worker, error) {
	if f.failures > 0 {
		f.failures--
		return nil, errors.New("offline")
	}
	return f.fakeRT.FindByKey(ctx, key)
}
func (f *flakyRuntime) Send(ctx context.Context, addr, msg string) (SendOutcome, error) {
	out, err := f.fakeRT.Send(ctx, addr, msg)
	if f.sendError {
		return SendOutcome{}, errors.New("offline")
	}
	return out, err
}

func TestProjectDispatch(t *testing.T) {
	a, b := newHarness(t, []store.NewTask{{}}), newHarness(t, []store.NewTask{{}})
	a.start()
	b.e.rt = a.rt
	b.start()
	if len(a.rt.started) != 2 || a.rt.started[0].Key == a.rt.started[1].Key {
		t.Fatal(a.rt.started)
	}
	c := newHarness(t, []store.NewTask{{}})
	key := c.e.dispatchKey(a.state(1))
	c.rt.byKey = map[string]Worker{key: {Address: "other", Live: true, Labels: map[string]string{"cera.project": a.e.cfg.Root}}}
	c.start()
	if got := c.want(1, StSendFailed); got.Terminal != "" {
		t.Fatal(got)
	}
}

func TestRedispatchLimit(t *testing.T) {
	for _, recovering := range []bool{true, false} {
		h := newHarness(t, []store.NewTask{{}})
		rt := &flakyRuntime{fakeRT: h.rt, failures: 5}
		h.e.rt = rt
		h.start()
		h.want(1, StSendFailed)
		if recovering {
			rt.failures = 0
			h.step()
			h.want(1, StDispatched)
			if len(rt.started) != 1 {
				t.Fatal(rt.started)
			}
		} else {
			if _, err := h.st.UpdateTask(h.ctx, 1, store.Change{To: StDispatched}); err != nil {
				t.Fatal(err)
			}
			h.step()
			h.want(1, StSendFailed)
			h.step()
			h.step()
			if got := h.want(1, StFailed); got.DispatchFailures != 3 || rt.failures != 2 {
				t.Fatal(got)
			}
		}
	}
}

func TestRecoverReportBeforeMissingWorker(t *testing.T) {
	h := newHarness(t, []store.NewTask{{}})
	h.start()
	h.e.OnWorker(h.ctx, Worker{Address: "t1", Live: true, Status: "working", Labels: h.rt.started[0].Labels})
	h.want(1, StWorking)
	if _, err := h.st.AddReport(h.ctx, store.Report{TaskID: 1, Status: "done", Commit: "pinned"}); err != nil {
		t.Fatal(err)
	}
	h.e.Reconcile(h.ctx, nil)
	h.want(1, StReported)
	h.step()
	h.want(1, StTested)
}

func TestSpecRecoveryAndAttempt(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Spec: "원본 지시", Check: "fail", Agent: "codex"}})
	h.e.cfg.CeraExe = `C:\Program Files\cera.exe`
	block := h.e.ceraDir("tasks")
	if err := os.WriteFile(block, nil, 0600); err != nil {
		t.Fatal(err)
	}
	r, _, err := h.e.CreatePlan(h.ctx, "g")
	if err == nil {
		t.Fatal("spec should fail")
	}
	if _, err := h.e.AcceptPlan(h.ctx, r.ID); err == nil {
		t.Fatal("accepted incomplete plan")
	}
	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	if _, err := h.e.AcceptPlan(h.ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	check := func(s string, n int) {
		suffix := fmt.Sprintf(`"C:\Program Files\cera.exe" report 1 --attempt %d --status done`, n)
		if !strings.Contains(s, "PowerShell: & "+suffix) || !strings.Contains(s, "cmd/sh: "+suffix) {
			t.Fatal(s)
		}
	}
	spec := readFileLimit(h.e.specPath(1), 8000)
	if !strings.Contains(spec, "원본 지시") || strings.Count(spec, "--attempt 0") != 6 {
		t.Fatal(spec)
	}
	check(spec, 0)
	if _, err := h.e.StartRun(h.ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	h.step()
	h.git.commits["cera/t1"] = []string{"c1"}
	h.report(1, "done")
	h.step()
	h.want(1, StWorking)
	check(h.rt.sent[0], 1)
	check(readFileLimit(h.e.specPath(1), 8000), 1)
	if got, err := h.e.Report(h.ctx, ReportInput{Task: 1, Summary: "x", Status: "done"}); err != nil || got.Accepted || !strings.Contains(got.Message, "--attempt 1") {
		t.Fatal(got, err)
	}
}

func TestMessageRecovery(t *testing.T) {
	for _, delivery := range []string{"pending", "sending", "failed", "unknown", "sendError"} {
		t.Run(delivery, func(t *testing.T) {
			h := newHarness(t, []store.NewTask{{}})
			h.start()
			m := &store.Message{ID: "run:1/task:1/attempt:1/rejected", Text: "changes"}
			if _, err := h.st.UpdateTask(h.ctx, 1, store.Change{To: StWorking, Set: map[string]any{"attempt": 1}, Message: m}); err != nil {
				t.Fatal(err)
			}
			if delivery == "sendError" {
				h.e.rt = &flakyRuntime{fakeRT: h.rt, sendError: true}
			} else if err := h.st.SetMessage(h.ctx, m.ID, delivery, 0); err != nil {
				t.Fatal(err)
			}
			h.step()
			h.step()
			want := 0
			if delivery == "pending" || delivery == "sendError" {
				want = 1
			}
			if len(h.rt.sent) != want {
				t.Fatal(h.rt.sent)
			}
			if got := h.state(1); delivery != "pending" && !strings.Contains(got.Note, "터미널") {
				t.Fatal(got)
			}
		})
	}
}

func TestDoneWinsAndWorkTimeout(t *testing.T) {
	h := newHarness(t, []store.NewTask{{}, {}})
	if h.e.cfg.WorkTimeoutMin != 60 {
		t.Fatal(h.e.cfg)
	}
	if err := os.WriteFile(filepath.Join(h.st.Dir, "config.json"), []byte(`{"work_timeout_min":2}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(h.e.cfg.Root, "cera")
	if err != nil || cfg.WorkTimeoutMin != 2 {
		t.Fatal(err, cfg)
	}
	h.e.cfg.WorkTimeoutMin = cfg.WorkTimeoutMin
	h.start()
	h.e.OnWorker(h.ctx, Worker{Address: "t1", Status: "done", Live: true, Turn: 1, Labels: h.rt.started[0].Labels})
	h.want(1, StFailed)
	h.e.OnWorker(h.ctx, Worker{Address: "t2", Status: "working", Live: true, Labels: h.rt.started[1].Labels})
	h.e.now = func() time.Time { return time.Now().Add(3 * time.Minute) }
	h.step()
	if got := h.want(2, StTimedOut); got.Terminal != "t2" {
		t.Fatal(got)
	}
	h.git.commits["cera/t2"] = []string{"after"}
	if !h.report(2, "done").Accepted {
		t.Fatal("late report rejected")
	}
}

func TestReviewDeadlineAndInactiveTasks(t *testing.T) {
	for _, state := range []string{StWorking, StBlocked, StTimedOut, StSendFailed, StFailed} {
		h := newHarness(t, []store.NewTask{{}, {}})
		h.start()
		if _, err := h.st.UpdateTask(h.ctx, 2, store.Change{To: state}); err != nil {
			t.Fatal(err)
		}
		h.git.commits["cera/t1"] = []string{"one"}
		h.report(1, "done")
		h.step()
		h.step()
		if state == StWorking {
			h.want(1, StTested)
			h.e.now = func() time.Time { return time.Now().Add(6 * time.Minute) }
			h.step()
		}
		h.want(1, StWaitingUser)
	}
}

type recordingGit struct {
	*fakeGit
	checks, stats, diffs atomic.Int32
	merging              atomic.Bool
	t                    *testing.T
	entered              chan struct{}
}

func (g *recordingGit) CheckWorktree(ctx context.Context, path, sha string) error {
	if sha != "old" || !strings.Contains(path, "checks") {
		g.t.Errorf("check %s at %s", sha, path)
	}
	g.checks.Add(1)
	return nil
}
func (g *recordingGit) DiffStat(ctx context.Context, base, sha string) (string, error) {
	if sha != "old" {
		g.t.Errorf("stat %s", sha)
	}
	g.stats.Add(1)
	return "", nil
}
func (g *recordingGit) Diff(ctx context.Context, base, sha string, max int) (string, bool, error) {
	if sha != "old" {
		g.t.Errorf("diff %s", sha)
	}
	g.diffs.Add(1)
	return "", false, nil
}
func (g *recordingGit) Merge(ctx context.Context, wt, target, sha, msg string) (MergeOutcome, error) {
	if target != "cera/run-1" {
		g.t.Errorf("target %s", target)
	}
	if _, ok := ctx.Deadline(); !ok {
		g.t.Error("merge has no timeout")
	}
	if g.merging.Swap(true) {
		g.t.Error("concurrent merges")
	}
	defer g.merging.Store(false)
	if g.entered != nil {
		close(g.entered)
		<-ctx.Done()
		return MergeOutcome{}, ctx.Err()
	}
	time.Sleep(15 * time.Millisecond)
	return g.fakeGit.Merge(ctx, wt, target, sha, msg)
}

func TestCommitAndCheckRecovery(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Check: "test"}})
	h.start()
	g := &recordingGit{fakeGit: h.git, t: t}
	h.e.git = g
	g.commits["cera/t1"] = []string{"old"}
	if r, err := h.e.Report(h.ctx, ReportInput{Task: 1, Status: "done", Summary: "x", Commit: "wrong"}); err != nil || r.Accepted {
		t.Fatal(r, err)
	}
	h.report(1, "done")
	g.commits["cera/t1"] = []string{"old", "new"}
	row, err := h.st.UpdateTask(h.ctx, 1, store.Change{To: StTesting})
	if err != nil {
		t.Fatal(err)
	}
	h.step()
	h.want(1, StTested)
	h.e.runTaskCheck(h.ctx, row)
	h.want(1, StTested)
	if _, err := h.st.UpdateTask(h.ctx, 1, store.Change{To: StTesting}); err != nil {
		t.Fatal(err)
	}
	h.e = New(h.e.cfg, h.st, g, h.j, h.rt, nil, nil)
	h.e.runChecks = func(context.Context, string, string, time.Duration) (string, bool, error) {
		t.Error("repeated check")
		return "", false, nil
	}
	h.step()
	h.step()
	if got := h.want(1, StWaitingUser); !strings.Contains(got.Note, "변경됨") {
		t.Fatal(got)
	}
	if g.checks.Load() != 1 || g.stats.Load() != 1 || g.diffs.Load() != 1 {
		t.Fatal("missing pinned operation")
	}
	if _, err := h.e.Decide(h.ctx, 1, true, "", ""); err != nil {
		t.Fatal(err)
	}
	h.step()
	h.want(1, StMerged)
	if len(g.merged) != 1 || g.merged[0] != "old" {
		t.Fatal(g.merged)
	}
}

func TestSerialMerges(t *testing.T) {
	h := newHarness(t, []store.NewTask{{}, {}})
	h.start()
	for i := int64(1); i <= 2; i++ {
		h.git.commits[taskBranch(i)] = []string{fmt.Sprint(i)}
		h.report(i, "done")
	}
	h.step()
	h.step()
	h.e.git = &recordingGit{fakeGit: h.git, t: t}
	for i := int64(1); i <= 2; i++ {
		if _, err := h.e.Decide(h.ctx, i, true, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	h.step()
	h.want(1, StMerged)
	h.want(2, StMerged)
}

type reviewStub struct {
	*fakeJudge
	entered chan struct{}
}

func (j *reviewStub) Review(ctx context.Context, id int64, items []ReviewItem) (ReviewResult, error) {
	if j.entered != nil {
		if _, ok := ctx.Deadline(); !ok {
			return ReviewResult{}, errors.New("review has no deadline")
		}
		close(j.entered)
		<-ctx.Done()
		return ReviewResult{}, ctx.Err()
	}
	return ReviewResult{Verdict: "concerns", Findings: []Finding{{TaskID: 55}}}, nil
}

func TestInvalidReview(t *testing.T) {
	h := newHarness(t, []store.NewTask{{}})
	h.start()
	h.git.commits[taskBranch(1)] = []string{"old"}
	h.report(1, "done")
	h.e.judge = &reviewStub{fakeJudge: h.j}
	h.step()
	h.step()
	if got := h.want(1, StWaitingUser); !strings.Contains(got.Note, "실패") {
		t.Fatal(got)
	}
}

func TestStepCancellation(t *testing.T) {
	for _, state := range []string{StTesting, StTested, StMerging} {
		t.Run(state, func(t *testing.T) {
			h := newHarness(t, []store.NewTask{{Check: "test"}})
			h.start()
			h.git.commits[taskBranch(1)] = []string{"old"}
			h.report(1, "done")
			if _, err := h.st.UpdateTask(h.ctx, 1, store.Change{To: state}); err != nil {
				t.Fatal(err)
			}
			entered := make(chan struct{})
			h.e.runChecks = func(ctx context.Context, _, _ string, _ time.Duration) (string, bool, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("no check deadline")
				}
				close(entered)
				<-ctx.Done()
				return "", false, ctx.Err()
			}
			h.e.judge = &reviewStub{fakeJudge: h.j, entered: entered}
			h.e.git = &recordingGit{fakeGit: h.git, t: t, entered: entered}
			ctx, cancel := context.WithCancel(h.ctx)
			defer cancel()
			if err := h.e.Step(ctx); err != nil {
				t.Fatal(err)
			}
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("never started")
			}
			cancel()
			done := make(chan struct{})
			go func() { h.e.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("did not cancel")
			}
			h.want(1, state)
		})
	}
}

func TestRecoverStartTimeoutAndLateBranchChange(t *testing.T) {
	h := newHarness(t, []store.NewTask{{}})
	h.e.cfg.StartTimeoutSec = 1
	h.start()
	h.e.now = func() time.Time { return time.Now().Add(2 * time.Second) }
	h.step()
	h.want(1, StSendFailed)
	k := h.rt.started[0].Key
	w := h.rt.byKey[k]
	w.Status = "working"
	h.rt.byKey[k] = w
	h.step()
	h.want(1, StWorking)
	if len(h.rt.started) != 1 {
		t.Fatal("duplicate start")
	}
	h.git.commits[taskBranch(1)] = []string{"old"}
	h.report(1, "done")
	h.step()
	h.step()
	if got := h.want(1, StWaitingUser); strings.Contains(got.Note, "변경됨") {
		t.Fatal(got)
	}
	h.git.commits[taskBranch(1)] = []string{"old", "extra"}
	h.step()
	if got := h.want(1, StWaitingUser); !strings.Contains(got.Note, "변경됨") {
		t.Fatal(got)
	}
}

func TestCacheKeyIncludesCommandAndEnvironment(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Check: "test"}})
	h.start()
	h.git.commits[taskBranch(1)] = []string{"old"}
	h.report(1, "done")
	row, err := h.st.UpdateTask(h.ctx, 1, store.Change{To: StTesting})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	h.e.runChecks = func(context.Context, string, string, time.Duration) (string, bool, error) {
		calls++
		return fmt.Sprint(calls), true, nil
	}
	for i, cmd := range []string{"test", "test", "test2", "test", "test2"} {
		if i == 4 {
			t.Setenv("CERA_TEST_CACHE", "different")
		}
		row.Check = cmd
		if ok, err := h.e.checkCommit(h.ctx, row, "old", h.e.checkOutputPath(row)); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if i == 3 && readFileLimit(h.e.checkOutputPath(row), 100) != "$ test\n1" {
			t.Fatal("overwritten cache entry")
		}
	}
	if calls != 3 {
		t.Fatal(calls)
	}
}

// 저장된 실패는 재사용하지 않고 다시 검사하며, 통과한 뒤에는 그 결과를 재사용한다.
func TestOnlyPassedCheckIsReused(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Check: "test"}})
	h.start()
	h.git.commits[taskBranch(1)] = []string{"old"}
	h.report(1, "done")
	row, err := h.st.UpdateTask(h.ctx, 1, store.Change{To: StTesting})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	h.e.runChecks = func(context.Context, string, string, time.Duration) (string, bool, error) {
		calls++
		return fmt.Sprint(calls), calls >= 3, nil
	}
	path := h.e.checkOutputPath(row)
	for i, want := range []struct {
		ok    bool
		calls int
	}{{false, 1}, {false, 2}, {true, 3}, {true, 3}} {
		ok, err := h.e.checkCommit(h.ctx, row, "old", path)
		if err != nil || ok != want.ok || calls != want.calls {
			t.Fatalf("%d: ok=%v calls=%d err=%v", i, ok, calls, err)
		}
		if got := readFileLimit(path, 100); got != fmt.Sprintf("$ test\n%d", want.calls) {
			t.Fatalf("%d: %q", i, got)
		}
	}
}
