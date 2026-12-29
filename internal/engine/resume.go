package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/wlsdn020416/cera/internal/meter"
	"github.com/wlsdn020416/cera/internal/store"
)

// 재부팅이나 hc 재시작으로 작업자가 사라진 작업을 이어서 하는 부분이다.

// ownWorker는 이 작업의 작업자를 찾는다. 재부팅 뒤 같은 주소를 다른 터미널이 쓸 수 있어 라벨까지 본다.
func (e *Engine) ownWorker(ctx context.Context, t store.TaskRow) (*Worker, error) {
	if t.Terminal == "" {
		return nil, nil
	}
	w, err := e.rt.Get(ctx, t.Terminal)
	if err != nil || w == nil {
		return nil, err
	}
	if w.Labels["cera.task"] != fmt.Sprint(t.ID) || w.Labels["cera.project"] != e.cfg.Root {
		return nil, nil
	}
	return w, nil
}

func (e *Engine) stopWorker(ctx context.Context, t store.TaskRow) error {
	w, err := e.ownWorker(ctx, t)
	if err != nil || w == nil {
		return err
	}
	return e.rt.Stop(ctx, t.Terminal)
}

func (e *Engine) sendWorker(ctx context.Context, t store.TaskRow, text string) (SendOutcome, error) {
	w, err := e.ownWorker(ctx, t)
	if err != nil {
		return SendOutcome{}, err
	}
	if w == nil || !w.Live {
		return SendOutcome{}, ErrGone
	}
	return e.rt.Send(ctx, t.Terminal, text)
}

func (e *Engine) session(t store.TaskRow) string {
	run, err := e.st.Run(context.Background(), t.RunID)
	if err != nil {
		return ""
	}
	return e.sessionOf(t, run)
}

// findSession은 대화 기록 파일이 실제로 남아 있을 때만 ID를 돌려준다. 없는 대화를 이으려 하면 에이전트가 바로 끝난다.
func findSession(t store.TaskRow, run store.Run) string {
	switch t.Agent {
	case "claude":
		if s, ok, err := meter.Claude(meter.ClaudeHome(), t.SessionID); err == nil && ok {
			return s.ID
		}
	case "codex": // Codex는 ID를 정해 줄 수 없어서 작업 폴더로 찾는다. 파일 이름이 시간순이라 마지막이 최근 대화다.
		if ss, _, err := meter.Codex(meter.CodexHome(), t.Worktree, time.UnixMilli(run.CreatedMs)); err == nil && len(ss) > 0 {
			return ss[len(ss)-1].ID
		}
	}
	return ""
}

// resumePrompt는 이어서 하는 작업자의 첫 지시다. 이전 대화를 잇지 못해도 통하도록 변경부터 확인하게 한다.
func (e *Engine) resumePrompt(t store.TaskRow, lang string) string {
	return e.continuePrompt(t, lang, false)
}

func (e *Engine) continuePrompt(t store.TaskRow, lang string, handoff bool) string {
	first := fmt.Sprintf("이 작업은 하던 중에 컴퓨터나 터미널이 꺼져 중단됐습니다. git status, git diff, git log로 지금까지의 변경을 먼저 확인하고 남은 부분을 이어서 하세요. "+
		"지시 파일 %s 을 다시 읽으세요. 보고 명령의 시도 번호가 바뀌었으니 그 파일 맨 아래 '보고' 절의 명령을 그대로 실행해야 끝난 것으로 처리됩니다.", t.SpecPath)
	prefix := " 처리할 수정 요청: "
	if lang == "en" {
		first = fmt.Sprintf("The computer or terminal stopped during this task. Inspect git status, git diff and git log before continuing the remaining work. Reread %s and use the command in the 'Report' section at the bottom to finish. The attempt number has changed. Respond and write the report summary in English.", t.SpecPath)
		prefix = " Requested changes: "
	}
	if handoff {
		if lang == "en" {
			first = fmt.Sprintf("The previous worker reached its usage limit. Keep all edits, including untracked and staged files. Inspect git status, git diff, git diff --cached and git log. Read %s and finish only the remaining work. Use the new report command at the bottom and respond in English.", t.SpecPath)
		} else {
			first = fmt.Sprintf("이전 작업자가 사용 한도에 도달했습니다. 미추적 파일과 스테이징한 변경을 포함해 기존 작업을 보존하세요. git status, git diff, git diff --cached, git log로 변경을 확인하고 %s 을 다시 읽어 남은 작업만 진행하세요. 끝나면 파일 맨 아래의 새 보고 명령을 사용하세요.", t.SpecPath)
		}
	}
	// 중단되기 전에 받은 수정 요청은 전달되지 않았을 수 있어 다시 알린다.
	prev := t
	prev.Attempt--
	messages, err := e.st.Messages(context.Background(), t.ID)
	if err != nil {
		return first
	}
	for _, m := range messages {
		if kind, ok := strings.CutPrefix(m.ID, attemptPrefix(prev)); ok && m.Sender == "engine" {
			if reason := e.changeReason(prev, kind, lang); reason != "" {
				first += prefix + strings.Join(strings.Fields(reason), " ")
			}
		}
	}
	return first
}
