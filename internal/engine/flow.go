package engine

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wlsdn020416/cera/internal/store"
)

// 작업 상태(설계 5장).
const (
	StPlanned     = "planned"
	StReady       = "ready"
	StDispatched  = "dispatched"
	StWorking     = "working"
	StBlocked     = "blocked"
	StReported    = "reported"
	StTesting     = "testing"
	StTested      = "tested" // 검사 통과, 묶음 리뷰 대기
	StWaitingUser = "waiting_user"
	StMerging     = "merging"
	StMerged      = "merged"
	StConflict    = "conflict"
	StSendFailed  = "send_failed"
	StFailed      = "failed"
)

// 작업자가 일하는 중으로 보는 상태.
var activeStates = []string{StDispatched, StWorking, StBlocked}

func in(s string, set ...string) bool {
	for _, x := range set {
		if s == x {
			return true
		}
	}
	return false
}

// ---- 한 단계 ----

// Step은 돌고 있는 실행마다 배정·리뷰·완료를 한 번 진행한다. 여러 번 불러도 안전하다(멱등).
func (e *Engine) Step(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	runs, err := e.st.Runs(ctx, "running")
	if err != nil {
		return err
	}
	for _, run := range runs {
		if err := e.stepRun(ctx, run); err != nil {
			e.log.Printf("run %d: %v", run.ID, err)
		}
	}
	return nil
}

func (e *Engine) stepRun(ctx context.Context, run store.Run) error {
	tasks, err := e.st.RunTasks(ctx, run.ID)
	if err != nil {
		return err
	}
	state := map[int64]string{}
	for _, t := range tasks {
		state[t.ID] = t.State
	}
	changed := false
	active, allMerged := 0, true
	pendingWork := false // 리뷰를 미루게 하는 상태(작업 중·검사 중)
	for _, t := range tasks {
		if t.State != StMerged {
			allMerged = false
		}
		if in(t.State, activeStates...) {
			active++
		}
		if in(t.State, StDispatched, StWorking, StBlocked, StReported, StTesting) {
			pendingWork = true
		}
	}
	if allMerged && len(tasks) > 0 {
		if err := e.st.SetRun(ctx, run.ID, []string{"running"}, "done", map[string]any{"finished_ms": e.now().UnixMilli()}, nil); err == nil {
			e.notify()
		}
		return nil
	}

	for _, t := range tasks {
		switch t.State {
		case StPlanned:
			ready := true
			for _, d := range t.DependsOn {
				if state[d] != StMerged {
					ready = false
				}
			}
			if ready {
				if _, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StPlanned}, To: StReady}); err == nil {
					t.State, changed = StReady, true
				}
			}
			if t.State != StReady {
				continue
			}
			fallthrough
		case StReady:
			if active >= e.cfg.Concurrency {
				continue
			}
			if err := e.dispatch(ctx, run, t); err != nil {
				e.log.Printf("task %d dispatch: %v", t.ID, err)
				_, _ = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StReady, StDispatched}, To: StSendFailed, Set: map[string]any{"note": "작업자를 띄우지 못함: " + err.Error()}})
			} else {
				active++
				pendingWork = true
			}
			changed = true
		case StDispatched:
			if t.Terminal == "" { // 띄우기 전에 멈췄다: 키로 찾아 보고 없으면 다시 띄운다
				if err := e.dispatch(ctx, run, t); err != nil {
					e.log.Printf("task %d redispatch: %v", t.ID, err)
				}
				changed = true
			} else if e.cfg.StartTimeoutSec > 0 && e.now().Sub(time.UnixMilli(t.Updated)) > time.Duration(e.cfg.StartTimeoutSec)*time.Second {
				_, _ = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StDispatched}, To: StSendFailed, Set: map[string]any{"note": "작업자가 정해진 시간 안에 일을 시작하지 않음(터미널을 확인하세요)"}})
				changed = true
			}
		case StReported, StTesting:
			tt := t
			e.background(fmt.Sprintf("check:%d:%d", t.ID, t.Attempt), func() { e.runTaskCheck(context.WithoutCancel(ctx), run, tt) })
		case StMerging:
			tt := t
			e.background(fmt.Sprintf("merge:%d", t.ID), func() { e.merge(context.WithoutCancel(ctx), run, tt) })
		}
	}

	// 묶음 리뷰: 검사 통과한 작업이 있고, 일하거나 검사 중인 작업이 없을 때 한 번에.
	if !pendingWork {
		var tested []store.TaskRow
		for _, t := range tasks {
			if t.State == StTested {
				tested = append(tested, t)
			}
		}
		if len(tested) > 0 {
			e.background(fmt.Sprintf("review:%d", run.ID), func() { e.review(context.WithoutCancel(ctx), run, tested) })
		}
	}
	if changed {
		e.notify()
	}
	return nil
}

// ---- 배정 ----

func (e *Engine) dispatchKey(t store.TaskRow) string {
	return fmt.Sprintf("run:%d/task:%d/attempt:%d/dispatch", t.RunID, t.ID, t.Attempt)
}

// dispatch는 worktree를 만들고 작업자를 띄운다. 키 라벨로 먼저 찾아 같은 작업자를 두 번 띄우지 않는다.
func (e *Engine) dispatch(ctx context.Context, run store.Run, t store.TaskRow) error {
	key := e.dispatchKey(t)
	wt, br := e.taskWorktree(t.ID), taskBranch(t.ID)
	if err := e.git.EnsureBranch(ctx, br, run.Branch); err != nil {
		return err
	}
	if err := e.git.EnsureWorktree(ctx, wt, br); err != nil {
		return err
	}
	// intent: 띄우기 전에 상태와 키를 먼저 남긴다.
	if t.State != StDispatched {
		if _, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StReady}, To: StDispatched, Key: key + "/intent",
			Set: map[string]any{"worktree": wt, "branch": br, "note": ""}}); err != nil {
			return err
		}
	}
	w, err := e.rt.FindByKey(ctx, key)
	if err != nil {
		return err
	}
	if w == nil || !w.Live {
		argv, sessionID, err := e.agentArgv(t)
		if err != nil {
			return err
		}
		started, err := e.rt.Start(ctx, StartSpec{
			Key: key, Name: fmt.Sprintf("cera-t%d", t.ID), Cwd: wt, Argv: argv,
			Labels: map[string]string{"cera.project": e.cfg.Root, "cera.run": fmt.Sprint(t.RunID), "cera.task": fmt.Sprint(t.ID), "cera.key": key},
		})
		if err != nil {
			return err
		}
		w = &started
		if sessionID != "" {
			t.SessionID = sessionID
		}
	}
	_, err = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StDispatched}, Key: key + "/done", Type: "task.started",
		Set: map[string]any{"terminal": w.Address, "start_turn": w.Turn, "session_id": t.SessionID}, Data: map[string]any{"terminal": w.Address}})
	return err
}

// agentArgv는 에이전트 실행 명령에 첫 지시(한 줄)를 붙인다. Claude는 대화 기록을 잇게 session id를 정한다.
func (e *Engine) agentArgv(t store.TaskRow) ([]string, string, error) {
	base, ok := e.cfg.Agents[t.Agent]
	if !ok || len(base) == 0 {
		return nil, "", fmt.Errorf("unknown agent %q (set it in .cera/config.json)", t.Agent)
	}
	argv := append([]string{}, base...)
	sid := ""
	if t.Agent == "claude" {
		sid = uuid4()
		argv = append(argv, "--session-id", sid)
	}
	first := fmt.Sprintf("작업 지시 파일 %s 을 읽고 그대로 작업하세요. 끝나면 그 파일 맨 아래 '보고' 절의 명령을 실행해야 작업이 끝난 것으로 처리됩니다.", t.SpecPath)
	return append(argv, first), sid, nil
}

func uuid4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// ---- 작업자 소식 ----

// OnWorker는 작업자 상태가 바뀔 때 데몬이 부른다(cera.task 라벨이 이 프로젝트의 작업인 터미널).
func (e *Engine) OnWorker(ctx context.Context, w Worker) {
	var id int64
	if _, err := fmt.Sscan(w.Labels["cera.task"], &id); err != nil || id == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	t, err := e.st.Task(ctx, id)
	if err != nil || (t.Terminal != "" && t.Terminal != w.Address) {
		return
	}
	var c *store.Change
	switch {
	case !w.Live:
		if in(t.State, activeStates...) {
			c = &store.Change{From: activeStates, To: StFailed, Set: map[string]any{"note": "작업자 터미널이 보고 없이 끝남"}}
		}
	case w.Status == "blocked":
		if in(t.State, StDispatched, StWorking) {
			c = &store.Change{From: []string{StDispatched, StWorking}, To: StBlocked, Set: map[string]any{"note": "작업자가 답을 기다림(" + kindWord(w.Kind) + ")"}}
		}
	case w.Status == "working" || w.Turn > t.StartTurn:
		if in(t.State, StDispatched, StBlocked, StSendFailed) {
			c = &store.Change{From: []string{StDispatched, StBlocked, StSendFailed}, To: StWorking, Set: map[string]any{"note": ""}}
		}
	case in(w.Status, "idle", "done") && t.State == StWorking:
		if t.Note == "" {
			c = &store.Change{From: []string{StWorking}, Set: map[string]any{"note": "작업자가 멈췄지만 아직 보고가 없음"}}
		}
	}
	if c == nil {
		return
	}
	if _, err := e.st.UpdateTask(ctx, id, *c); err == nil {
		e.notify()
		e.Kick()
	}
}

func kindWord(k string) string {
	switch k {
	case "permission":
		return "승인"
	case "question":
		return "질문"
	case "auth":
		return "인증"
	}
	return "확인"
}

// ---- 보고 ----

// ReportInput은 cera report가 보내는 내용이다.
type ReportInput struct {
	Task    int64  `json:"task"`
	Attempt *int   `json:"attempt,omitempty"` // 비면 현재 시도
	Status  string `json:"status"`
	Summary string `json:"summary"`
	File    string `json:"file,omitempty"`
	Commit  string `json:"commit,omitempty"`
}

// ReportResult는 보고 처리 결과다. Accepted=false면 Message에 고칠 방법이 있다.
type ReportResult struct {
	Accepted  bool     `json:"accepted"`
	Duplicate bool     `json:"duplicate,omitempty"`
	State     string   `json:"state"`
	Message   string   `json:"message"`
	OutScope  []string `json:"out_of_scope,omitempty"`
}

const reportUsage = `예: cera report 7 --status done --summary "로그인 버튼 추가"`

// Report는 작업자의 보고를 받는다(설계 6.3). 형식이 틀리면 거절하고 고칠 방법을 돌려준다.
func (e *Engine) Report(ctx context.Context, in ReportInput) (ReportResult, error) {
	in.Summary = strings.TrimSpace(in.Summary)
	if !inSet(in.Status, "done", "blocked", "failed") {
		return ReportResult{Message: "status는 done, blocked, failed 중 하나여야 합니다. " + reportUsage}, nil
	}
	if in.Summary == "" || utf8.RuneCountInString(in.Summary) > 200 || strings.ContainsAny(in.Summary, "\r\n") {
		return ReportResult{Message: "summary는 한 줄, 1~200자여야 합니다. 자세한 내용은 --file 로 주세요. " + reportUsage}, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	t, err := e.st.Task(ctx, in.Task)
	if errors.Is(err, store.ErrNotFound) {
		return ReportResult{Message: fmt.Sprintf("작업 %d 이(가) 없습니다.", in.Task)}, nil
	}
	if err != nil {
		return ReportResult{}, err
	}
	attempt := t.Attempt
	if in.Attempt != nil {
		attempt = *in.Attempt
	}
	if attempt != t.Attempt {
		return ReportResult{State: t.State, Message: fmt.Sprintf("오래된 시도(%d)의 보고입니다. 현재 시도는 %d 입니다.", attempt, t.Attempt)}, nil
	}
	run, err := e.st.Run(ctx, t.RunID)
	if err != nil {
		return ReportResult{}, err
	}
	var out []string
	if in.Status == "done" {
		if dirty, err := e.git.Dirty(ctx, t.Worktree); err != nil {
			return ReportResult{}, err
		} else if len(dirty) > 0 {
			return ReportResult{State: t.State, Message: "커밋 안 된 변경이 있습니다. 커밋한 뒤 다시 보고하세요: " + strings.Join(head(dirty, 8), ", ")}, nil
		}
		commits, err := e.git.Commits(ctx, run.Branch, t.Branch)
		if err != nil {
			return ReportResult{}, err
		}
		if len(commits) == 0 {
			return ReportResult{State: t.State, Message: "이 작업 브랜치(" + t.Branch + ")에 커밋이 없습니다. 커밋한 뒤 다시 보고하세요."}, nil
		}
		if in.Commit == "" {
			in.Commit = commits[len(commits)-1]
		}
		if files, err := e.git.ChangedFiles(ctx, run.Branch, t.Branch); err == nil {
			out = e.git.OutOfScope(files, t.Scope)
		}
	}
	inserted, err := e.st.AddReport(ctx, store.Report{TaskID: t.ID, Attempt: attempt, Status: in.Status, Summary: in.Summary, File: in.File, Commit: in.Commit})
	if err != nil {
		return ReportResult{}, err
	}
	if !inserted {
		return ReportResult{Accepted: true, Duplicate: true, State: t.State, Message: "이미 받은 보고입니다."}, nil
	}
	from := []string{StDispatched, StWorking, StBlocked, StSendFailed}
	note := ""
	if len(out) > 0 {
		note = "범위 밖 변경: " + strings.Join(head(out, 5), ", ")
	}
	var to string
	switch in.Status {
	case "done":
		to = StReported
	case "blocked":
		to, note = StBlocked, "작업자 보고: "+in.Summary
	case "failed":
		to, note = StFailed, "작업자 보고: "+in.Summary
	}
	nt, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: from, To: to, Set: map[string]any{"note": note},
		Data: map[string]any{"status": in.Status, "summary": in.Summary, "commit": in.Commit, "out_of_scope": out}})
	if errors.Is(err, store.ErrStale) {
		return ReportResult{State: t.State, Message: fmt.Sprintf("지금 상태(%s)에서는 보고를 받지 않습니다.", t.State)}, nil
	}
	if err != nil {
		return ReportResult{}, err
	}
	e.notify()
	e.Kick()
	msg := "보고를 받았습니다."
	if to == StReported {
		msg = "보고를 받았습니다. 검사를 시작합니다."
	}
	return ReportResult{Accepted: true, State: nt.State, Message: msg, OutScope: out}, nil
}

func inSet(s string, set ...string) bool { return in(s, set...) }

func head(s []string, n int) []string {
	if len(s) > n {
		return append(append([]string{}, s[:n]...), fmt.Sprintf("외 %d개", len(s)-n))
	}
	return s
}

// ---- 검사 ----

func (e *Engine) checkOutputPath(t store.TaskRow) string {
	return e.ceraDir("checks", fmt.Sprintf("t%d-a%d.txt", t.ID, t.Attempt))
}

// runTaskCheck는 완료 조건 검사를 작업 worktree에서 돌린다. 실패하면 시도 한도 안에서 작업자에게 되돌려 보낸다.
func (e *Engine) runTaskCheck(ctx context.Context, run store.Run, t store.TaskRow) {
	if t.State == StReported {
		nt, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StReported}, To: StTesting})
		if err != nil {
			return
		}
		t = nt
		e.notify()
	}
	if strings.TrimSpace(t.Check) == "" {
		_, _ = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StTesting}, To: StTested, Set: map[string]any{"note": "검사 명령 없음"}})
		return
	}
	output, ok, err := e.runChecks(ctx, t.Worktree, t.Check, time.Duration(e.cfg.CheckTimeoutSec)*time.Second)
	path := e.checkOutputPath(t)
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte("$ "+t.Check+"\n"+output), 0o644)
	if err != nil && !ok {
		output += "\n" + err.Error()
	}
	if ok {
		_, _ = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StTesting}, To: StTested, Set: map[string]any{"note": ""}, Data: map[string]any{"check": "pass", "output": path}})
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if t.Attempt+1 >= e.cfg.MaxAttempts {
		_, _ = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StTesting}, To: StFailed, Set: map[string]any{"note": fmt.Sprintf("검사 실패, 시도 한도(%d) 도달: %s", e.cfg.MaxAttempts, path)}, Data: map[string]any{"check": "fail", "output": path}})
		return
	}
	nt, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StTesting}, To: StWorking, Type: "task.test_failed",
		Set: map[string]any{"attempt": t.Attempt + 1, "note": "검사 실패, 작업자에게 되돌림"}, Data: map[string]any{"check": "fail", "output": path}})
	if err != nil {
		return
	}
	msg := fmt.Sprintf("[cera] 완료 조건 검사가 실패했습니다. 출력: %s . 고친 뒤 커밋하고 다시 보고하세요(시도 %d): \"%s\" report %d --status done --summary \"...\"",
		path, nt.Attempt, e.ceraExe(), t.ID)
	e.sendEngine(ctx, nt, fmt.Sprintf("run:%d/task:%d/attempt:%d/test_failed", t.RunID, t.ID, nt.Attempt), msg)
}

func (e *Engine) ceraExe() string {
	if e.cfg.CeraExe == "" {
		return "cera"
	}
	return e.cfg.CeraExe
}

// runCheck는 검사 명령 한 줄을 셸로 돌린다(Windows는 cmd /C). 출력은 끝 64KB만 남긴다.
func runCheck(ctx context.Context, dir, line string, timeout time.Duration) (string, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", line)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", line)
	}
	cmd.Dir = dir
	hideConsole(cmd)
	b, err := cmd.CombinedOutput()
	if len(b) > 64<<10 {
		b = append([]byte("…(앞부분 잘림)\n"), b[len(b)-64<<10:]...)
	}
	if ctx.Err() == context.DeadlineExceeded {
		return string(b), false, fmt.Errorf("검사 시간 초과(%s)", timeout)
	}
	return string(b), err == nil, err
}

// ---- 리뷰 ----

func (e *Engine) review(ctx context.Context, run store.Run, tasks []store.TaskRow) {
	items := make([]ReviewItem, 0, len(tasks))
	for _, t := range tasks {
		item := ReviewItem{TaskID: t.ID, Title: t.Title, Spec: readFileLimit(t.SpecPath, 8000)}
		if reps, err := e.st.Reports(ctx, t.ID); err == nil && len(reps) > 0 {
			r := reps[len(reps)-1]
			item.Report = r.Summary
			if r.File != "" {
				item.Report += "\n\n" + readFileLimit(r.File, 4000)
			}
		}
		item.DiffStat, _ = e.git.DiffStat(ctx, run.Branch, t.Branch)
		item.Diff, _, _ = e.git.Diff(ctx, run.Branch, t.Branch, 60<<10)
		item.CheckOutput = tail(readFileLimit(e.checkOutputPath(t), 1<<20), 4000)
		items = append(items, item)
	}
	res, err := e.judge.Review(ctx, run.ID, items)
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, t := range tasks {
		note := "리뷰 통과"
		var mine []Finding
		if err != nil {
			note = "리뷰 판단 실패(직접 확인하세요): " + err.Error()
		} else {
			for _, f := range res.Findings {
				if f.TaskID == t.ID {
					mine = append(mine, f)
				}
			}
			if len(mine) > 0 {
				note = fmt.Sprintf("리뷰 지적 %d건", len(mine))
			}
		}
		_, _ = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StTested}, To: StWaitingUser, Set: map[string]any{"note": note},
			Data: map[string]any{"verdict": res.Verdict, "summary": res.Summary, "findings": mine}})
	}
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

// ---- 사람의 결정 ----

// Decide는 승인·반려다. 승인하면 실행 브랜치에 병합하고, 반려하면 의견을 작업자에게 보낸다. key로 중복을 막는다.
func (e *Engine) Decide(ctx context.Context, taskID int64, approve bool, comment, key string) (store.TaskRow, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, err := e.st.Task(ctx, taskID)
	if err != nil {
		return t, err
	}
	if key != "" {
		if done, _ := e.st.HasEvent(ctx, "decide:"+key); done {
			return t, nil
		}
	}
	if approve {
		nt, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StWaitingUser, StConflict}, To: StMerging, Key: keyOr(key, "decide:", ""), Data: map[string]any{"decision": "approve", "comment": comment}})
		if err != nil {
			return t, staleMsg(err, t.State, "승인")
		}
		e.notify()
		e.Kick()
		return nt, nil
	}
	if t.Attempt+1 >= e.cfg.MaxAttempts {
		nt, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StWaitingUser, StConflict}, To: StFailed, Key: keyOr(key, "decide:", ""),
			Set: map[string]any{"note": "반려, 시도 한도 도달"}, Data: map[string]any{"decision": "reject", "comment": comment}})
		e.notify()
		return nt, staleMsg(err, t.State, "반려")
	}
	nt, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StWaitingUser, StConflict}, To: StWorking, Key: keyOr(key, "decide:", ""),
		Set: map[string]any{"attempt": t.Attempt + 1, "note": "반려, 작업자에게 되돌림"}, Data: map[string]any{"decision": "reject", "comment": comment}})
	if err != nil {
		return t, staleMsg(err, t.State, "반려")
	}
	path := e.ceraDir("feedback", fmt.Sprintf("t%d-a%d.md", t.ID, nt.Attempt))
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte("# 작업 "+fmt.Sprint(t.ID)+" 반려 의견\n\n"+strings.TrimSpace(comment)+"\n"), 0o644)
	msg := fmt.Sprintf("[cera] 사용자가 반려했습니다. 의견: %s . 고친 뒤 커밋하고 다시 보고하세요(시도 %d): \"%s\" report %d --status done --summary \"...\"", path, nt.Attempt, e.ceraExe(), t.ID)
	e.sendEngine(ctx, nt, fmt.Sprintf("run:%d/task:%d/attempt:%d/rejected", t.RunID, t.ID, nt.Attempt), msg)
	e.notify()
	return nt, nil
}

func keyOr(key, prefix, def string) string {
	if key == "" {
		return def
	}
	return prefix + key
}

func staleMsg(err error, state, what string) error {
	if errors.Is(err, store.ErrStale) {
		return fmt.Errorf("지금 상태(%s)에서는 %s할 수 없습니다", state, what)
	}
	return err
}

// merge는 승인된 작업 브랜치를 실행 브랜치 worktree에 병합한다(사용자 작업 폴더는 건드리지 않음).
func (e *Engine) merge(ctx context.Context, run store.Run, t store.TaskRow) {
	res, err := e.git.Merge(ctx, e.runWorktree(run.ID), t.Branch, fmt.Sprintf("cera: 작업 %d %s", t.ID, t.Title))
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case err != nil:
		_, _ = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StMerging}, To: StConflict, Set: map[string]any{"note": "병합 실패: " + err.Error()}})
	case res.Conflict:
		_, _ = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StMerging}, To: StConflict,
			Set: map[string]any{"note": "병합 충돌: " + strings.Join(head(res.Files, 5), ", ")}, Data: map[string]any{"files": res.Files}})
	default:
		_, _ = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StMerging}, To: StMerged, Set: map[string]any{"note": ""}, Data: map[string]any{"commit": res.Commit, "already": res.AlreadyMerged}})
	}
}

// ---- 전송 ----

// sendEngine은 엔진 신호를 작업자에게 보낸다. 같은 키는 한 번만(messages 표가 intent·done 기록).
func (e *Engine) sendEngine(ctx context.Context, t store.TaskRow, key, text string) {
	if _, err := e.send(ctx, t, key, "engine", text); err != nil {
		e.log.Printf("task %d send: %v", t.ID, err)
	}
}

// SendResult는 사람이 보낸 프롬프트의 결과다.
type SendResult struct {
	Delivered string `json:"delivered"` // started, pasted, duplicate, unknown
	Turn      uint64 `json:"turn"`
}

// Send는 사람이 작업자에게 프롬프트를 보낸다. key는 멱등성 키.
func (e *Engine) Send(ctx context.Context, taskID int64, text, key string) (SendResult, error) {
	t, err := e.st.Task(ctx, taskID)
	if err != nil {
		return SendResult{}, err
	}
	if key == "" {
		key = uuid4()
	}
	return e.send(ctx, t, "user:"+key, "user", text)
}

func (e *Engine) send(ctx context.Context, t store.TaskRow, id, sender, text string) (SendResult, error) {
	if t.Terminal == "" {
		return SendResult{}, fmt.Errorf("작업 %d 에 작업자가 없습니다", t.ID)
	}
	m, inserted, err := e.st.AddMessage(ctx, store.Message{ID: id, TaskID: t.ID, Sender: sender, Text: text})
	if err != nil {
		return SendResult{}, err
	}
	if !inserted {
		if m.Delivered == "pending" {
			// 앞선 시도가 보냈는지 모른다: 다시 보내지 않고 확인을 맡긴다(설계 15장 P0-4).
			return SendResult{Delivered: "unknown"}, nil
		}
		return SendResult{Delivered: "duplicate", Turn: m.Turn}, nil
	}
	out, err := e.rt.Send(ctx, t.Terminal, text)
	if err != nil {
		delivered := "failed"
		if errors.Is(err, ErrBlocked) {
			delivered = "blocked"
		}
		_ = e.st.SetMessage(ctx, id, delivered, 0)
		return SendResult{}, err
	}
	_ = e.st.SetMessage(ctx, id, out.Delivered, out.Turn)
	return SendResult{Delivered: out.Delivered, Turn: out.Turn}, nil
}

// ---- 조회 ----

// TaskDetail은 화면의 작업 상세다.
type TaskDetail struct {
	Task     store.TaskRow   `json:"task"`
	Spec     string          `json:"spec"`
	Reports  []store.Report  `json:"reports"`
	Messages []store.Message `json:"messages"`
	Events   []store.Event   `json:"events"`
}

// Detail은 작업 상세를 돌려준다.
func (e *Engine) Detail(ctx context.Context, taskID int64) (TaskDetail, error) {
	t, err := e.st.Task(ctx, taskID)
	if err != nil {
		return TaskDetail{}, err
	}
	d := TaskDetail{Task: t, Spec: readFileLimit(t.SpecPath, 64<<10)}
	d.Reports, _ = e.st.Reports(ctx, taskID)
	d.Messages, _ = e.st.Messages(ctx, taskID)
	d.Events, _ = e.st.TaskEvents(ctx, taskID, 100)
	return d, nil
}

// TaskDiff는 작업 브랜치의 변경이다.
type TaskDiff struct {
	Files     []string `json:"files"`
	Stat      string   `json:"stat"`
	Diff      string   `json:"diff"`
	Truncated bool     `json:"truncated"`
}

// Diff는 작업 브랜치가 실행 브랜치에서 바꾼 것을 돌려준다.
func (e *Engine) Diff(ctx context.Context, taskID int64) (TaskDiff, error) {
	t, err := e.st.Task(ctx, taskID)
	if err != nil {
		return TaskDiff{}, err
	}
	run, err := e.st.Run(ctx, t.RunID)
	if err != nil {
		return TaskDiff{}, err
	}
	if t.Branch == "" || run.Branch == "" {
		return TaskDiff{Files: []string{}}, nil
	}
	var d TaskDiff
	if d.Files, err = e.git.ChangedFiles(ctx, run.Branch, t.Branch); err != nil {
		return d, err
	}
	d.Stat, _ = e.git.DiffStat(ctx, run.Branch, t.Branch)
	d.Diff, d.Truncated, err = e.git.Diff(ctx, run.Branch, t.Branch, 2<<20)
	return d, err
}

// Reconcile은 데몬이 다시 떴을 때 일하던 작업과 실제 작업자를 맞춘다. live는 지금 살아 있는 작업자들.
func (e *Engine) Reconcile(ctx context.Context, live []Worker) {
	alive := map[string]Worker{}
	for _, w := range live {
		alive[w.Address] = w
	}
	runs, err := e.st.Runs(ctx, "running", "paused")
	if err != nil {
		return
	}
	for _, run := range runs {
		tasks, _ := e.st.RunTasks(ctx, run.ID)
		for _, t := range tasks {
			if !in(t.State, StWorking, StBlocked, StDispatched) || t.Terminal == "" {
				continue
			}
			if w, ok := alive[t.Terminal]; ok {
				e.OnWorker(ctx, w)
				continue
			}
			e.OnWorker(ctx, Worker{Address: t.Terminal, Live: false, Labels: map[string]string{"cera.task": fmt.Sprint(t.ID)}})
		}
	}
	e.Kick()
}
