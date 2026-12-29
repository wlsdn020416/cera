package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wlsdn020416/cera/internal/agents"
	"github.com/wlsdn020416/cera/internal/store"
)

const StLimited = "usage_limit"

func (e *Engine) preferences() agents.Settings {
	if e.cfg.AgentSettings != nil {
		return e.cfg.AgentSettings()
	}
	return agents.Defaults()
}

// Only inspect the end of a stopped worker's visible screen. Never use the
// conversation history, a percentage in the footer, or an approval prompt.
func (e *Engine) workerLimited(ctx context.Context, t store.TaskRow, w Worker) bool {
	if !in(t.State, StWorking, StDispatched, StBlocked, StSendFailed) || reportedBlock(t) || w.Lost || w.Address == "" || agents.Other(t.Agent) == "" {
		return false
	}
	if w.Status == "error" && (agents.IsLimit(w.Message) || w.Kind == "usage_limit_reached") {
		return true
	}
	if w.Status == "blocked" && !in(w.Kind, "permission", "question", "auth", "trust") && agents.IsLimit(w.Message) {
		return true
	}
	if w.Live && !in(w.Status, "error", "done", "idle") {
		return false
	}
	if w.Live && w.Status == "idle" && t.State != StWorking && w.Turn <= t.StartTurn {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	text, err := e.rt.Tail(ctx, w.Address, 0)
	if err != nil {
		return false
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for _, line := range lines[max(0, len(lines)-12):] {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "❯") || strings.HasPrefix(line, "›") || strings.HasPrefix(line, ">") {
			continue
		}
		if agents.LimitNotice(line) {
			return true
		}
	}
	return false
}

func (e *Engine) autoSwitch(ctx context.Context, t store.TaskRow) bool {
	if !e.preferences().AutoSwitch {
		return false
	}
	used, err := e.st.HasEvent(ctx, autoKey(t))
	if err != nil || used {
		return false
	}
	_, err = e.handoff(ctx, t, agents.Other(t.Agent), true, "")
	if err != nil && !errors.Is(err, ErrOffline) {
		e.log.Printf("task %d automatic switch: %v", t.ID, err)
	}
	return err == nil
}

func autoKey(t store.TaskRow) string { return fmt.Sprintf("task:%d/auto-switch", t.ID) }

// SwitchAgent rejects stale cards, including a second click after the new
// worker has already exhausted its own quota.
func (e *Engine) SwitchAgent(ctx context.Context, id int64, attempt int, agent string) (store.TaskRow, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, err := e.st.Task(ctx, id)
	if err != nil {
		return t, err
	}
	if t.Attempt != attempt || agent == "" || agent != agents.Other(t.Agent) {
		return t, store.ErrStale
	}
	return e.handoff(ctx, t, agent, false, "")
}

// Caller holds e.mu. Stop the previous writer before releasing the task to
// dispatch. The same branch, working tree and untracked files stay in place.
func (e *Engine) handoff(ctx context.Context, t store.TaskRow, agent string, auto bool, retryKey string) (store.TaskRow, error) {
	if t.State != StLimited || len(e.cfg.Agents[agent]) == 0 || t.Worktree == "" || t.Branch == "" {
		return t, store.ErrStale
	}
	run, err := e.st.Run(ctx, t.RunID)
	if err != nil {
		return t, err
	}
	if !in(run.State, "running", "paused") {
		return t, store.ErrStale
	}
	if check, ok := e.rt.(interface{ CheckAgent(string) error }); ok {
		if err := check.CheckAgent(e.cfg.Agents[agent][0]); err != nil {
			return t, err
		}
	}
	w, err := e.ownWorker(ctx, t)
	if err != nil {
		return t, err
	}
	if w != nil && w.Live {
		if w.Status == "working" {
			return t, errors.New("작업자가 아직 실행 중입니다")
		}
		if err := e.rt.Stop(ctx, t.Terminal); err != nil {
			return t, err
		}
	}
	key := attemptPrefix(t) + "handoff"
	if auto {
		key = autoKey(t)
	}
	typ := "task.switched"
	if agent == t.Agent {
		typ = "task.limit_retry"
		key = keyOr(retryKey, "retry:", key)
	}
	nt, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StLimited}, Attempt: &t.Attempt, To: StReady, Type: typ, Key: key,
		Set:  map[string]any{"agent": agent, "model": "", "attempt": t.Attempt + 1, "resumes": t.Resumes + 1, "resume": true, "terminal": "", "session_id": "", "start_turn": 0, "dispatch_failures": 0, "work_started_ms": 0, "note": ""},
		Data: map[string]any{"from": t.Agent, "to": agent, "auto": auto, "attempt": t.Attempt + 1}})
	if err == nil {
		e.notify()
		e.Kick()
	}
	return nt, err
}
