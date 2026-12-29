package engine

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wlsdn020416/cera/internal/store"
)

func (h *harness) worker(id int64) Worker {
	w, _ := h.rt.Get(h.ctx, h.state(id).Terminal)
	return *w
}

func TestWorkerLanguagePerDispatch(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Agent: "codex"}, {Agent: "codex", Spec: "원본 지시", Check: "fail"}})
	lang := "ko"
	h.e.cfg.Language = func() string { return lang }
	h.e.cfg.Concurrency = 1
	h.start()
	first := h.want(1, StDispatched)
	spec := readFileLimit(first.SpecPath, 8000)
	args := h.rt.started[0].Argv
	if got := args[len(args)-1]; got != "작업 지시 파일 "+first.SpecPath+" 을 읽고 그대로 작업하세요. 끝나면 그 파일 맨 아래 '보고' 절의 명령을 실행해야 작업이 끝난 것으로 처리됩니다." {
		t.Fatal(got)
	}

	lang = "en"
	h.e.cfg.Concurrency = 2
	h.step()
	second := h.want(2, StDispatched)
	args = h.rt.started[1].Argv
	if !strings.Contains(args[len(args)-1], "report summary in English") || !strings.Contains(readFileLimit(second.SpecPath, 8000), "## Report") {
		t.Fatal(args)
	}
	if got := readFileLimit(first.SpecPath, 8000); got != spec {
		t.Fatal("이미 배정한 작업의 지시가 바뀌었습니다")
	}
	// 본문이 DB에 없는 예전 작업도 영어 지시에서 복원할 수 있다.
	second.SpecBody = nil
	if body, err := specBody(second); err != nil || body != "원본 지시" {
		t.Fatalf("restored %q, %v", body, err)
	}
	h.git.commits["cera/t2"] = []string{"c2"}
	h.report(2, "done")
	h.step()
	h.want(2, StWorking)
	if len(h.rt.sent) != 1 || !strings.Contains(h.rt.sent[0], "summary in English") || !strings.Contains(h.rt.sent[0], "t2-a0.txt") {
		t.Fatalf("change request = %q", h.rt.sent)
	}
	h.rt.byKey = nil
	h.e.Reconcile(h.ctx, nil)
	h.want(2, StInterrupted)
	if _, err := h.e.Retry(h.ctx, 2, ""); err != nil {
		t.Fatal(err)
	}
	h.step()
	h.want(2, StDispatched)
	args = h.rt.started[2].Argv
	if got := args[len(args)-1]; !strings.Contains(got, "report summary in English") || !strings.Contains(got, "t2-a0.txt") || strings.Contains(got, "--attempt") {
		t.Fatal(got)
	}
}

// 재부팅: 작업자가 목록에서 사라지면 실패가 아니라 중단이고, 이어서 하면 같은 대화로 다시 띄운다.
func TestResumeAfterReboot(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Agent: "claude", Size: "small"}})
	h.e.sessionOf = func(t store.TaskRow, _ store.Run) string { return t.SessionID }
	h.start()
	w := h.worker(1)
	w.Status = "working"
	h.e.OnWorker(h.ctx, w)
	before := h.want(1, StWorking)
	h.rt.byKey = nil
	h.e.Reconcile(h.ctx, nil)
	h.want(1, StInterrupted)
	h.step()
	if len(h.rt.started) != 1 {
		t.Fatal("묻지 않고 다시 띄웠다")
	}
	if _, err := h.e.Retry(h.ctx, 1, "k"); err != nil {
		t.Fatal(err)
	}
	h.step()
	got := h.want(1, StDispatched)
	argv := h.rt.started[1].Argv
	i := slices.Index(argv, "--resume")
	if i < 0 || argv[i+1] != before.SessionID || slices.Contains(argv, "--session-id") || got.SessionID != before.SessionID {
		t.Fatalf("%q", argv)
	}
	if !strings.Contains(argv[len(argv)-1], "중단") || h.rt.started[1].Cwd != h.rt.started[0].Cwd {
		t.Fatalf("%q", argv)
	}
	// 중단은 시도 한도와 모델 크기에 세지 않는다.
	if got.Attempt != 1 || got.Tries() != 0 || EffectiveSize(got) != "small" || got.Resume {
		t.Fatalf("%+v", got)
	}
	if len(h.rt.stopped) != 0 {
		t.Fatal(h.rt.stopped)
	}
}

func TestResumeWithoutSession(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Agent: "claude"}, {Agent: "codex"}})
	h.e.sessionOf = func(t store.TaskRow, _ store.Run) string {
		if t.Agent == "codex" {
			return "codex-id"
		}
		return ""
	}
	h.start()
	old := h.state(1).SessionID
	h.rt.byKey = nil
	h.e.Reconcile(h.ctx, nil)
	for _, id := range []int64{1, 2} {
		h.want(id, StInterrupted)
		if _, err := h.e.Retry(h.ctx, id, ""); err != nil {
			t.Fatal(err)
		}
	}
	h.step()
	claude, codex := h.rt.started[2].Argv, h.rt.started[3].Argv
	if slices.Contains(claude, "--resume") || !slices.Contains(claude, "--session-id") || h.state(1).SessionID == old {
		t.Fatalf("%q", claude)
	}
	if codex[1] != "resume" || codex[len(codex)-2] != "codex-id" || h.state(2).SessionID != "" {
		t.Fatalf("%q", codex)
	}
}

// 스스로 끝난 작업자는 지금처럼 실패이고, 다시 시도하면 새 대화다.
func TestExitedWorkerStillFails(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Agent: "claude"}})
	h.start()
	w := h.worker(1)
	w.Live = false
	h.e.Reconcile(h.ctx, []Worker{w})
	h.want(1, StFailed)
	if got, err := h.e.Retry(h.ctx, 1, ""); err != nil || got.SessionID != "" || got.Resume || got.Tries() != 1 {
		t.Fatalf("%+v %v", got, err)
	}
}

// hc에 붙기 전에는 시간 초과도 배정도 하지 않는다.
func TestHoldUntilWorkersKnown(t *testing.T) {
	h := newHarness(t, []store.NewTask{{}, {DependsOn: []int{1}}, {}})
	h.e.cfg.Concurrency = 1
	h.start()
	w := h.worker(1)
	w.Status = "working"
	h.e.OnWorker(h.ctx, w)
	h.e.now = func() time.Time { return time.Now().Add(10 * time.Hour) }
	h.e.cfg.Concurrency = 3
	h.e.Hold()
	h.step()
	h.want(1, StWorking)
	if len(h.rt.started) != 1 {
		t.Fatal(h.rt.started)
	}
	h.e.now = time.Now
	h.e.Reconcile(h.ctx, []Worker{w})
	h.step()
	h.want(1, StWorking)
	if len(h.rt.started) != 2 {
		t.Fatal(h.rt.started)
	}
}

type offlineRT struct{ *fakeRT }

func (offlineRT) FindByKey(context.Context, string) (*Worker, error) { return nil, ErrOffline }

func TestOfflineIsNotADispatchFailure(t *testing.T) {
	h := newHarness(t, []store.NewTask{{}})
	h.e.rt = offlineRT{h.rt}
	h.start()
	for range 5 {
		h.step()
	}
	if got := h.state(1); got.DispatchFailures != 0 || got.State == StFailed {
		t.Fatalf("%+v", got)
	}
	h.e.rt = h.rt
	h.step()
	h.want(1, StDispatched)
	if len(h.rt.started) != 1 {
		t.Fatal(h.rt.started)
	}
}

// 같은 주소를 남의 터미널이 쓰고 있으면 끝내지도, 말을 보내지도 않는다. 반려 의견은 이어서 할 때 전한다.
func TestRejectWithoutWorker(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Agent: "claude"}})
	h.start()
	if _, err := h.st.UpdateTask(h.ctx, 1, store.Change{To: StWaitingUser}); err != nil {
		t.Fatal(err)
	}
	h.rt.byKey = map[string]Worker{"other": {Address: h.state(1).Terminal, Live: true, Labels: map[string]string{"cera.task": "1", "cera.project": "/다른/곳"}}}
	if _, err := h.e.Decide(h.ctx, 1, false, "색을 바꿔", "k"); err != nil {
		t.Fatal(err)
	}
	h.want(1, StInterrupted)
	if _, err := h.e.Retry(h.ctx, 1, ""); err != nil {
		t.Fatal(err)
	}
	h.step()
	argv := h.rt.started[1].Argv
	if len(h.rt.sent) != 0 || len(h.rt.stopped) != 0 || !strings.Contains(argv[len(argv)-1], "의견: "+h.e.ceraDir("feedback", "t1-a1.md")) {
		t.Fatalf("%v %v %q", h.rt.sent, h.rt.stopped, argv[len(argv)-1])
	}
}
