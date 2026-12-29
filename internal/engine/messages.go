package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/wlsdn020416/cera/internal/store"
)

func attemptPrefix(t store.TaskRow) string {
	return fmt.Sprintf("run:%d/task:%d/attempt:%d/", t.RunID, t.ID, t.Attempt)
}

func (e *Engine) feedbackPath(id int64, attempt int) string {
	return e.ceraDir("feedback", fmt.Sprintf("t%d-a%d.md", id, attempt))
}

// 수정 요청을 받은 시도 번호로 경로를 복원한다. 재개할 때는 이전 메시지의 문구에 의존하지 않는다.
func (e *Engine) changeReason(t store.TaskRow, kind, lang string) string {
	switch kind {
	case "rejected":
		path := e.feedbackPath(t.ID, t.Attempt)
		if lang == "en" {
			return "The user requested changes. Read the feedback in " + path
		}
		return "사용자가 반려했습니다. 의견: " + path
	case "test_failed":
		t.Attempt-- // 직전 시도의 검사 결과
		if lang == "en" {
			return "The acceptance check failed. Read the output in " + e.checkOutputPath(t)
		}
		return "완료 조건 검사가 실패했습니다. 출력: " + e.checkOutputPath(t)
	}
	return ""
}

// 호출자는 e.mu를 잡는다. 전이 전에 종료되면 검사 캐시 또는 사용자 결정으로 다시 시작한다.
func (e *Engine) requestChanges(ctx context.Context, t store.TaskRow, c store.Change, kind, lang string) (store.TaskRow, error) {
	c.Attempt = &t.Attempt
	next := t
	next.Attempt++
	c.To = StWorking
	c.Set = map[string]any{"attempt": next.Attempt, "work_started_ms": e.now().UnixMilli(), "note": "수정 요청 전송 대기"}
	reason := e.changeReason(next, kind, lang)
	instruction, summary := " . 고친 뒤 커밋하고 다음 중 하나로 다시 보고하세요.\n", "한 줄 요약"
	if lang == "en" {
		instruction, summary = "\nCommit the fix and report again using the command for your shell. Write the summary in English.\n", "one-line summary"
	}
	c.Message = &store.Message{ID: attemptPrefix(next) + kind, Text: "[cera] " + reason + instruction + e.reportCommands(t.Agent, t.ID, next.Attempt, "done", summary)}
	nt, err := e.st.UpdateTask(ctx, t.ID, c)
	if err != nil {
		return t, err
	}
	e.deliverMessage(ctx, nt, lang)
	e.notify()
	e.Kick()
	return e.st.Task(ctx, t.ID)
}

func (e *Engine) recoverMessage(ctx context.Context, t store.TaskRow) bool {
	if t.Attempt == 0 || t.State != StWorking {
		return false
	}
	return e.deliverMessage(ctx, t, "")
}

func (e *Engine) deliverMessage(ctx context.Context, t store.TaskRow, lang string) bool {
	messages, err := e.st.Messages(ctx, t.ID)
	if err != nil {
		return false
	}
	for _, m := range messages {
		if m.Sender != "engine" || !strings.HasPrefix(m.ID, attemptPrefix(t)) {
			continue
		}
		before := m.Delivered
		switch m.Delivered {
		case "started":
			if t.Note == "수정 요청 전송 대기" {
				return e.messageNote(ctx, t, "수정 요청 전송됨")
			}
			return false
		case "pending":
			if lang == "" {
				lang = e.language()
			}
			if err := e.writeSpec(t, lang); err != nil {
				return e.messageNote(ctx, t, "지시 파일 복구 실패: "+err.Error())
			}
			claimed, err := e.st.ClaimMessage(ctx, m.ID)
			if err != nil || !claimed {
				return false
			}
			if t.Terminal == "" {
				m.Delivered = "failed"
			} else {
				out, err := e.sendWorker(ctx, t, m.Text)
				if errors.Is(err, ErrGone) {
					// 의견은 이어서 할 때 첫 지시로 다시 전한다.
					_ = e.st.SetMessage(ctx, m.ID, "failed", 0)
					_, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{t.State}, Attempt: &t.Attempt, To: StInterrupted,
						Set: map[string]any{"note": "수정 요청을 받을 작업자가 없음. 이어서 하면 의견부터 처리합니다"}})
					return err == nil
				}
				m.Delivered, m.Turn = out.Delivered, out.Turn
				if err != nil {
					m.Delivered = "failed"
					e.log.Printf("task %d send: %v", t.ID, err)
				}
				if m.Delivered == "" {
					m.Delivered = "unknown"
				}
			}
		case "sending":
			m.Delivered = "unknown"
		}
		if m.Delivered != before {
			if err := e.st.SetMessage(ctx, m.ID, m.Delivered, m.Turn); err != nil {
				return false
			}
		}
		if m.Delivered == "started" {
			return e.messageNote(ctx, t, "수정 요청 전송됨")
		}
		return e.messageNote(ctx, t, "수정 요청 전송 실패 또는 확인 불가("+m.Delivered+"), 터미널 확인 후 필요하면 다시 보내세요")
	}
	return e.messageNote(ctx, t, "수정 요청 기록 없음, 터미널 확인 후 다시 보내세요")
}

func (e *Engine) messageNote(ctx context.Context, t store.TaskRow, note string) bool {
	if t.Note == note {
		return false
	}
	_, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{t.State}, Attempt: &t.Attempt, Set: map[string]any{"note": note}})
	return err == nil
}
