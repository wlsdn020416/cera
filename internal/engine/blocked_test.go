package engine

import (
	"testing"

	"github.com/wlsdn020416/cera/internal/store"
)

func (h *harness) reportBlocked(id int64, summary string) {
	h.t.Helper()
	attempt := h.state(id).Attempt
	r, err := h.e.Report(h.ctx, ReportInput{Task: id, Attempt: &attempt, Status: "blocked", Summary: summary})
	if err != nil || !r.Accepted || r.Duplicate {
		h.t.Fatal(r, err)
	}
	h.wantReason(id, summary)
}

func (h *harness) wantReason(id int64, summary string) {
	h.t.Helper()
	if got := h.want(id, StBlocked); got.Note != "작업자 보고: "+summary {
		h.t.Fatalf("note = %q", got.Note)
	}
}

// turn은 가짜 hc의 작업자를 바꾸고 그 소식을 엔진에 알린다.
func (h *harness) turn(id int64, status string, turn uint64) Worker {
	h.t.Helper()
	w := h.worker(id)
	w.Status, w.Turn = status, turn
	h.rt.byKey[w.Labels["cera.key"]] = w
	h.e.OnWorker(h.ctx, w)
	return w
}

// 막힘을 보고한 뒤 어떤 식으로 끝나도 상태와 사유가 남는다.
func TestReportedBlockSurvivesWorkerEnd(t *testing.T) {
	ends := map[string]func(*harness, Worker){
		"done":  func(h *harness, w Worker) { w.Status = "done"; h.e.OnWorker(h.ctx, w) },
		"error": func(h *harness, w Worker) { w.Status = "error"; h.e.OnWorker(h.ctx, w) },
		"exit":  func(h *harness, w Worker) { w.Live = false; h.e.OnWorker(h.ctx, w) },
		"lost":  func(h *harness, w Worker) { h.rt.byKey = nil; h.e.Reconcile(h.ctx, nil) },
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, []store.NewTask{{}})
			h.start()
			h.turn(1, "working", 1)
			h.reportBlocked(1, "API 키가 필요함")
			// 보고 명령을 실행한 차례가 아직 끝나지 않아 working 소식이 더 온다.
			w := h.turn(1, "working", 1)
			h.wantReason(1, "API 키가 필요함")
			end(h, w)
			h.step()
			h.wantReason(1, "API 키가 필요함")
		})
	}
}

// 답을 받아 새 차례를 시작하면 다시 작업 중이고, 그 뒤 보고 없이 끝나면 실패다. 다시 막히면 새 사유가 남는다.
func TestReportedBlockResumes(t *testing.T) {
	for _, again := range []string{"", "API 키가 필요함", "권한이 필요함"} {
		h := newHarness(t, []store.NewTask{{}})
		h.start()
		h.turn(1, "working", 1)
		h.reportBlocked(1, "API 키가 필요함")
		h.turn(1, "working", 2)
		h.want(1, StWorking)
		if again != "" {
			h.reportBlocked(1, again)
		}
		w := h.turn(1, "working", 2)
		w.Live = false
		h.e.OnWorker(h.ctx, w)
		if again == "" {
			h.want(1, StFailed)
		} else {
			h.wantReason(1, again)
		}
	}
}

// 승인 대기로 막힌 채 보고 없이 끝난 작업은 그대로 실패다.
func TestUnreportedBlockStillFails(t *testing.T) {
	h := newHarness(t, []store.NewTask{{}})
	h.start()
	w := h.turn(1, "blocked", 1)
	h.want(1, StBlocked)
	w.Live = false
	h.e.OnWorker(h.ctx, w)
	h.want(1, StFailed)
}

// 막힘을 보고한 작업은 배정 자리를 잡아 두지 않고, 다시 시도할 수 있다.
func TestReportedBlockFreesSlotAndRetries(t *testing.T) {
	h := newHarness(t, []store.NewTask{{}, {}})
	h.e.cfg.Concurrency = 1
	h.start()
	h.want(2, StReady)
	h.reportBlocked(1, "API 키가 필요함")
	h.step()
	h.want(2, StDispatched)
	if _, err := h.e.Retry(h.ctx, 1, "k"); err != nil {
		t.Fatal(err)
	}
	if got := h.want(1, StReady); got.Attempt != 1 {
		t.Fatal(got)
	}
}
