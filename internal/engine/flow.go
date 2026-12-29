package engine

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wlsdn020416/cera/internal/claudeinv"
	"github.com/wlsdn020416/cera/internal/quota"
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
	StTimedOut    = "timed_out"
	StSendFailed  = "send_failed"
	StFailed      = "failed"
	StInterrupted = "interrupted" // 재부팅 등으로 작업자 터미널이 사라짐. 이어서 할 수 있다
)

const (
	reviewWaitLimit = 5 * time.Minute
	reviewTimeout   = 10 * time.Minute
	mergeTimeout    = 2 * time.Minute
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
	held := e.held.Load()
	for i, t := range tasks {
		if e.recoverReport(ctx, t) || (!held && (e.expire(ctx, t) || e.recoverMessage(ctx, t))) {
			tasks[i], err = e.st.Task(ctx, t.ID)
			if err != nil {
				return err
			}
			e.notify()
		}
		// 놓친 시작 이벤트를 먼저 복구해야 이 작업자도 배정 한도에 들어간다.
		if !held && tasks[i].State == StSendFailed && tasks[i].Terminal != "" {
			e.recheckWorker(ctx, tasks[i])
		}
	}
	state := map[int64]string{}
	for _, t := range tasks {
		state[t.ID] = t.State
	}
	changed := false
	active, err := e.st.CountTasks(ctx, activeStates...)
	if err != nil {
		return err
	}
	// 막힘을 보고한 작업자는 일을 멈췄거나 끝났으므로 배정 자리를 차지하지 않는다.
	stopped, err := e.st.CountNoted(ctx, StBlocked, reportNote)
	if err != nil {
		return err
	}
	active -= stopped
	allMerged := true
	pendingWork := false // 리뷰를 미루게 하는 상태(작업 중·검사 중)
	for _, t := range tasks {
		if t.State != StMerged {
			allMerged = false
		}
		if in(t.State, StDispatched, StWorking, StReported, StTesting) {
			pendingWork = true
		}
	}
	if allMerged && len(tasks) > 0 {
		if err := e.st.SetRun(ctx, run.ID, []string{"running"}, "done", map[string]any{"finished_ms": e.now().UnixMilli()}, nil); err == nil {
			e.notify()
		}
		return nil
	}

	var merges, tested []store.TaskRow
	reviewDue := false
	for _, t := range tasks {
		switch t.State {
		case StLimited:
			if !held && e.autoSwitch(ctx, t) {
				changed, pendingWork = true, true
			}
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
		case StReady, StSendFailed, StDispatched:
			if held || t.Terminal != "" || (t.State != StDispatched && active >= e.cfg.Concurrency) {
				continue
			}
			if err := e.dispatch(ctx, run, t); errors.Is(err, ErrOffline) {
				continue // hc가 다시 붙으면 이어서 배정한다. 배정 실패로 세지 않는다.
			} else if err != nil {
				failures := t.DispatchFailures + 1
				to := StSendFailed
				if failures >= e.cfg.MaxAttempts {
					to = StFailed
				}
				_, _ = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StReady, StDispatched, StSendFailed}, To: to, Set: map[string]any{"dispatch_failures": failures, "note": fmt.Sprintf("작업자 배정 실패 (%d/%d): %v", failures, e.cfg.MaxAttempts, err)}})
			} else {
				if t.State != StDispatched {
					active++
				}
				pendingWork = true
			}
			changed = true
		case StReported, StTesting:
			e.background(fmt.Sprintf("check:%d:%d", t.ID, t.Attempt), func() { e.runTaskCheck(ctx, t) })
		case StWaitingUser:
			if e.checkBranch(ctx, t) {
				changed = true
			}
		case StMerging:
			merges = append(merges, t)
		case StTested:
			tested = append(tested, t)
			if e.now().Sub(time.UnixMilli(t.Updated)) >= reviewWaitLimit {
				reviewDue = true
			}
		}
	}
	if len(merges) > 0 {
		e.background(fmt.Sprintf("merge:%d", run.ID), func() {
			for _, t := range merges {
				if ctx.Err() != nil {
					return
				}
				e.merge(ctx, run, t)
			}
		})
	}
	if len(tested) > 0 && (!pendingWork || reviewDue) {
		e.background(fmt.Sprintf("review:%d", run.ID), func() { e.review(ctx, run, tested) })
	}
	if changed {
		e.notify()
	}
	return nil
}

func (e *Engine) checkBranch(ctx context.Context, t store.TaskRow) bool {
	if strings.Contains(t.Note, "작업 브랜치 변경됨") {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r, err := e.completedReport(ctx, t)
	if err != nil {
		return false
	}
	warning := e.branchWarning(ctx, t, r.Commit)
	if !strings.Contains(warning, "변경됨") {
		return false
	}
	_, err = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StWaitingUser}, Attempt: &t.Attempt, Set: map[string]any{"note": t.Note + warning}})
	return err == nil
}

func (e *Engine) expire(ctx context.Context, t store.TaskRow) bool {
	var to, note string
	switch {
	case t.State == StDispatched && t.Terminal != "" && e.cfg.StartTimeoutSec > 0 && e.now().Sub(time.UnixMilli(t.Updated)) >= time.Duration(e.cfg.StartTimeoutSec)*time.Second:
		to, note = StSendFailed, "작업자가 정해진 시간 안에 일을 시작하지 않음(터미널을 확인하세요)"
	case t.State == StWorking:
		start := t.WorkStarted
		if start == 0 {
			start = t.Updated
		}
		if e.now().Sub(time.UnixMilli(start)) < time.Duration(e.cfg.WorkTimeoutMin)*time.Minute {
			return false
		}
		to, note = StTimedOut, "작업 시간 초과, 터미널에서 진행 상황을 확인하세요"
	default:
		return false
	}
	_, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{t.State}, To: to, Set: map[string]any{"note": note}})
	return err == nil
}

// ---- 배정 ----

func (e *Engine) dispatchKey(t store.TaskRow) string {
	project := sha256.Sum256([]byte(filepath.Clean(e.cfg.Root)))
	return fmt.Sprintf("project:%x/run:%d/task:%d/attempt:%d/dispatch", project[:8], t.RunID, t.ID, t.Attempt)
}

// 이미 주소를 받은 작업자는 중복으로 띄우지 않는다. 놓친 시작 이벤트만 복구한다.
func (e *Engine) recheckWorker(ctx context.Context, t store.TaskRow) {
	if t.DispatchFailures >= e.cfg.MaxAttempts {
		return
	}
	w, err := e.rt.FindByKey(ctx, e.dispatchKey(t))
	if err == nil && w != nil && w.Live && w.Address == t.Terminal && w.Labels["cera.project"] == e.cfg.Root {
		e.workerState(ctx, t, *w)
	}
	_, _ = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StSendFailed}, Set: map[string]any{"dispatch_failures": t.DispatchFailures + 1}})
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
	if err := e.prepareWorktree(ctx, wt); err != nil {
		return err
	}
	// intent: 띄우기 전에 상태와 키를 먼저 남긴다.
	if t.State != StDispatched || t.Worktree == "" || t.Branch == "" {
		if _, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StReady, StSendFailed, StDispatched}, To: StDispatched, Key: key + "/intent",
			Set: map[string]any{"worktree": wt, "branch": br, "note": ""}}); err != nil {
			return err
		}
	}
	w, err := e.rt.FindByKey(ctx, key)
	if err != nil {
		return err
	}
	// 이전 버전의 intent만 있는 경우 기존 키와 프로젝트 라벨이 모두 맞아야 이어 쓴다.
	if w == nil && in(t.State, StDispatched, StSendFailed) {
		legacy := attemptPrefix(t) + "dispatch"
		exists, err := e.st.HasEvent(ctx, legacy+"/intent")
		if err != nil {
			return err
		}
		if exists {
			old, err := e.rt.FindByKey(ctx, legacy)
			if err != nil {
				return err
			}
			if old != nil && old.Labels["cera.project"] == e.cfg.Root {
				w = old
			}
		}
	}
	if w != nil && w.Live && w.Labels["cera.project"] != e.cfg.Root {
		return errors.New("다른 프로젝트의 작업자 라벨")
	}
	model := t.Model
	if w == nil || !w.Live {
		// 재연결한 작업자의 지시는 그대로 둔다. 새 작업자는 파일과 첫 지시에 같은 언어를 쓴다.
		lang := e.language()
		if err := e.writeSpec(t, lang); err != nil {
			return err
		}
		argv, sessionID, err := e.agentArgv(t, lang)
		model = e.modelLabel(t)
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
	if w.Address == "" {
		return errors.New("빈 터미널 주소")
	}
	nt, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StDispatched}, Key: key + "/done", Type: "task.started",
		Set: map[string]any{"terminal": w.Address, "start_turn": w.Turn, "session_id": t.SessionID, "model": model, "resume": false}, Data: map[string]any{"terminal": w.Address, "size": t.Size, "model": model}})
	if err == nil && w.Live && w.Status != "" {
		e.workerState(ctx, nt, *w)
	}
	return err
}

// agentArgv는 에이전트 실행 명령에 첫 지시(한 줄)를 붙인다. Claude는 대화 기록을 잇게 session id를 정한다.
func (e *Engine) agentArgv(t store.TaskRow, lang string) ([]string, string, error) {
	base, ok := e.cfg.Agents[t.Agent]
	if !ok || len(base) == 0 {
		return nil, "", fmt.Errorf("unknown agent %q (set it in .cera/config.json)", t.Agent)
	}
	argv := append([]string{}, base...)
	old := "" // 이어 갈 이전 대화
	handoff := false
	if t.Resume {
		var err error
		handoff, err = e.st.IsHandoff(context.Background(), t)
		if err != nil {
			return nil, "", err
		}
		if !handoff {
			old = e.session(t)
		}
	}
	// 크기에 맞는 모델 옵션은 값을 여러 개 받는 옵션들보다 앞에 둔다.
	argv = append(argv, e.cfg.SizeArgs(t.Agent, EffectiveSize(t))...)
	sid := ""
	if t.Agent == "claude" {
		sid = uuid4()
		// 지시·반려 의견·검사 출력 파일은 worktree 밖(.cera/...)에 있어 읽을 때마다 허락을 묻는다: 그 폴더들만 허용.
		// --add-dir은 값을 여러 개 받으므로 반드시 다른 옵션 앞에 둔다(뒤에 두면 첫 지시를 폴더로 먹는다).
		// cera를 이름만으로 부를 수 있게 작업자 세션의 PATH 앞에 cera 폴더를 넣는다(허용 규칙이 이 형태에서만 와일드카드로 맞는다).
		// 작업자 설정(설정창): 고르지 않은 스킬·플러그인·MCP를 끄고 도구를 줄여 기본 컨텍스트를 줄인다.
		ws, err := LoadWorkerSettings(e.cfg.WorkerFile)
		if err != nil {
			e.log.Printf("worker settings: %v (모두 끈 기본값으로 띄웁니다)", err)
			ws = WorkerSettings{}
		}
		if ws.AutoMode {
			argv = withPermissionMode(argv, "auto")
		}
		extra, s := claudeWorkerArgs(ws, claudeinv.Load(claudeinv.Home(), e.cfg.Root), e.cfg.CeraExe)
		argv = append(argv, extra...)
		if s != "" {
			s = withStatusLine(s, quota.StatusLine(e.cfg.CeraExe, claudeinv.Home(), e.cfg.Root, t.Worktree))
			argv = append(argv, "--settings", s)
		}
		argv = append(argv, "--add-dir", filepath.Dir(t.SpecPath), e.ceraDir("feedback"), e.ceraDir("checks"))
		// 사용자가 허락한 세 가지(검사 명령, 커밋, cera report)만 묻지 않고 실행한다. --allowedTools도 값을 여러 개 받는다.
		argv = append(argv, "--allowedTools")
		argv = append(argv, claudeAllowed(t.Check, e.cfg.CeraExe)...)
		if old != "" {
			sid = old
			argv = append(argv, "--resume", sid)
		} else {
			argv = append(argv, "--session-id", sid)
		}
	}
	first := fmt.Sprintf("작업 지시 파일 %s 을 읽고 그대로 작업하세요. 끝나면 그 파일 맨 아래 '보고' 절의 명령을 실행해야 작업이 끝난 것으로 처리됩니다.", t.SpecPath)
	if t.Resume {
		first = e.continuePrompt(t, lang, handoff)
	} else if lang == "en" {
		first = fmt.Sprintf("Read the task file %s and follow its instructions. To finish, run the command in the 'Report' section at the bottom. Respond and write the report summary in English.", t.SpecPath)
	}
	if old != "" && t.Agent == "codex" {
		argv = append(append([]string{argv[0], "resume"}, argv[1:]...), old)
	}
	return append(argv, first), sid, nil
}

// claudeAllowed는 Claude 작업자에게 미리 허용할 명령 규칙이다. Windows에서는 PowerShell 도구로도 실행하므로 두 형태를 같이 준다.
// 규칙은 접두어 일치("명령 *")라서, 묶은 명령(&&)은 각 부분이 모두 허용돼야 묻지 않는다.
func claudeAllowed(check, ceraExe string) []string {
	var cmds []string
	if c := strings.TrimSpace(check); c != "" && !strings.ContainsAny(c, "\r\n") {
		// Claude는 묶인 명령(a && b)을 부분마다 따로 검사하므로 각 부분도 허용한다.
		parts := []string{c}
		for _, sep := range []string{"&&", "||", ";", "|"} {
			var next []string
			for _, p := range parts {
				next = append(next, strings.Split(p, sep)...)
			}
			parts = next
		}
		seen := map[string]bool{}
		for _, p := range append([]string{c}, parts...) {
			if p = strings.TrimSpace(p); p != "" && !seen[p] {
				seen[p] = true
				cmds = append(cmds, p, p+" *")
			}
		}
	}
	cmds = append(cmds, "git add *", "git commit *")
	if ceraExe != "" {
		cmds = append(cmds, "cera report *") // 따옴표 경로 + & 형태는 와일드카드 규칙이 맞지 않아(실측) 이름으로 부르게 한다
	}
	var rules []string
	for _, tool := range []string{"Bash", "PowerShell"} {
		for _, c := range cmds {
			rules = append(rules, tool+"("+c+")")
		}
	}
	return rules
}

// EffectiveSize는 새 작업자를 띄울 때 쓸 크기다: 계획의 크기에서 지금까지의 시도 횟수만큼 한 단계씩 올린다
// (검사 실패·반려·다시 시도마다 시도 번호가 오른다). 이미 떠 있는 작업자는 바꾸지 않는다.
func EffectiveSize(t store.TaskRow) string {
	base := store.NormSize(t.Size)
	i := slices.Index(store.Sizes, base) + t.Tries()
	if i >= len(store.Sizes) {
		i = len(store.Sizes) - 1
	}
	return store.Sizes[i]
}

// modelLabel은 화면에 보여 줄 "크기 · 모델" 표시다.
func (e *Engine) modelLabel(t store.TaskRow) string {
	size := EffectiveSize(t)
	args := e.cfg.SizeArgs(t.Agent, size)
	for i, a := range args {
		if (a == "--model" || a == "-m") && i+1 < len(args) {
			return size + " · " + args[i+1]
		}
		if a == "-c" && i+1 < len(args) {
			if v, ok := strings.CutPrefix(args[i+1], "model_reasoning_effort="); ok {
				return size + " · 추론 " + strings.Trim(v, "\"")
			}
		}
	}
	return size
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
	if err != nil || t.Terminal == "" || t.Terminal != w.Address || (w.Labels["cera.project"] != "" && w.Labels["cera.project"] != e.cfg.Root) {
		return
	}
	if e.recoverReport(ctx, t) {
		return
	}
	// 재시작 스냅샷의 done은 전송 대기 중인 새 시도가 아니라 이전 시도의 결과다.
	if w.Live && w.Status == "done" && t.State == StWorking && t.Attempt > 0 && e.recoverMessage(ctx, t) {
		e.notify()
		return
	}
	e.workerState(ctx, t, w)
}

const (
	reportNote = store.ReportNote
	idleNote   = "작업자가 멈췄지만 아직 보고가 없음"
)

// reportedBlock은 화면의 "다시 시도" 버튼과 같은 판정을 쓴다(reported_block 필드).
func reportedBlock(t store.TaskRow) bool { return t.ReportedBlock }

// afterReport는 막힘을 보고한 작업자가 그 뒤 새 차례를 시작했거나 이미 끝냈는지 본다.
// 일하는 중이면 그 상태가 된 시각을 보고 시각과 비교한다. 보고할 때 차례를 조회하지 못했어도 구분할 수 있다.
// 끝났으면 차례 번호로 본다. 보고한 차례가 끝나며 1 오르므로, 그보다 크면 중간의 working 소식을 놓쳤어도 새 차례가 끝난 것이다.
func afterReport(t store.TaskRow, w Worker) bool {
	if w.Status != "working" {
		return w.Turn > t.StartTurn+1
	}
	if w.StatusMs > 0 {
		return w.StatusMs > t.Updated
	}
	return w.Turn > t.StartTurn
}

func (e *Engine) workerState(ctx context.Context, t store.TaskRow, w Worker) {
	// 일하는 차례를 기억해 두면 보고할 때 조회가 실패해도 그 차례의 끝을 알아본다.
	newer := w.Live && w.Status == "working" && w.Turn > t.StartTurn
	var c *store.Change
	switch {
	case e.workerLimited(ctx, t, w):
		c = &store.Change{From: []string{t.State}, Attempt: &t.Attempt, To: StLimited, Set: map[string]any{"note": ""}, Data: map[string]any{"agent": t.Agent}}
	case reportedBlock(t) && !afterReport(t, w):
		// 막힘을 보고한 차례의 남은 소식과 종료는 사유를 덮지 않는다.
		if newer {
			c = &store.Change{From: []string{StBlocked}, Set: map[string]any{}}
		}
	case !w.Live || w.Status == "error":
		if in(t.State, StDispatched, StWorking, StBlocked, StSendFailed) {
			c = &store.Change{From: []string{t.State}, To: StFailed, Set: map[string]any{"note": "작업자 터미널이 보고 없이 끝남"}}
			if w.Live {
				c.Set["note"] = "작업자가 오류로 멈춤. 터미널을 확인하세요"
			}
			if !w.Live && w.Lost {
				c.To, c.Set = StInterrupted, map[string]any{"note": "작업자 터미널이 사라져 중단됨. 이어서 할 수 있습니다"}
			}
		}
	case w.Status == "blocked":
		if in(t.State, StDispatched, StWorking, StSendFailed) || reportedBlock(t) {
			c = &store.Change{From: []string{t.State}, To: StBlocked, Set: map[string]any{"note": "작업자가 답을 기다림(" + kindWord(w.Kind) + ")"}}
		}
	case w.Status == "done":
		if in(t.State, StDispatched, StWorking, StBlocked, StSendFailed) {
			c = &store.Change{From: []string{t.State}, To: StFailed, Set: map[string]any{"note": "작업자가 완료됐지만 보고가 없음"}}
		}
	case w.Status == "working" || w.Turn > t.StartTurn:
		if in(t.State, StDispatched, StBlocked, StSendFailed) {
			c = &store.Change{From: []string{StDispatched, StBlocked, StSendFailed}, To: StWorking, Set: map[string]any{"note": "", "work_started_ms": e.now().UnixMilli()}}
			if w.Status == "idle" && reportedBlock(t) { // 새 차례가 이미 멈췄다
				c.Set["note"] = idleNote
			}
		} else if newer && t.State == StWorking {
			c = &store.Change{From: []string{StWorking}, Set: map[string]any{}}
		}
	case w.Status == "idle" && t.State == StWorking:
		if t.Note == "" {
			c = &store.Change{From: []string{StWorking}, Set: map[string]any{"note": idleNote}}
		}
	}
	if c == nil {
		return
	}
	if newer {
		c.Set["start_turn"] = w.Turn
	}
	if _, err := e.st.UpdateTask(ctx, t.ID, *c); err == nil {
		e.notify()
		e.Kick()
		if in(c.To, StFailed, StInterrupted, StLimited) {
			e.workerDone(t)
		}
	}
}

func (e *Engine) workerDone(t store.TaskRow) {
	if e.cfg.WorkerDone != nil {
		e.cfg.WorkerDone(t.Agent)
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
	case "trust":
		return "폴더 신뢰"
	}
	return "확인"
}

// ---- 보고 ----

// ReportInput은 cera report가 보내는 내용이다.
type ReportInput struct {
	Task    int64  `json:"task"`
	Attempt *int   `json:"attempt,omitempty"` // 첫 시도만 생략 가능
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

const reportUsage = `예: cera report 7 --attempt 0 --status done --summary "로그인 버튼 추가"`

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
	attempt := 0
	if in.Attempt != nil {
		attempt = *in.Attempt
	}
	if in.Attempt == nil && t.Attempt != 0 {
		return ReportResult{State: t.State, Message: fmt.Sprintf("--attempt %d 옵션이 필요합니다.", t.Attempt)}, nil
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
		if t.Branch == "" || t.Worktree == "" {
			return ReportResult{State: t.State, Message: "작업 브랜치가 아직 없습니다."}, nil
		}
		if dirty, err := e.git.Dirty(ctx, t.Worktree); err != nil {
			return ReportResult{}, err
		} else if len(dirty) > 0 {
			return ReportResult{State: t.State, Message: "커밋 안 된 변경이 있습니다. 커밋한 뒤 다시 보고하세요: " + strings.Join(head(dirty, 8), ", ")}, nil
		}
		sha, err := e.git.Head(ctx, t.Branch)
		if err != nil {
			return ReportResult{}, err
		}
		if sha == "" || in.Commit != "" && !strings.EqualFold(in.Commit, sha) {
			return ReportResult{State: t.State, Message: "--commit이 작업 브랜치 HEAD와 다릅니다."}, nil
		}
		in.Commit = sha
		commits, err := e.git.Commits(ctx, run.Branch, sha)
		if err != nil {
			return ReportResult{}, err
		}
		if len(commits) == 0 {
			return ReportResult{State: t.State, Message: "이 작업 브랜치(" + t.Branch + ")에 커밋이 없습니다. 커밋한 뒤 다시 보고하세요."}, nil
		}
		files, err := e.git.ChangedFiles(ctx, run.Branch, sha)
		if err != nil {
			return ReportResult{}, err
		}
		out = e.git.OutOfScope(files, t.Scope)
	}
	r := store.Report{TaskID: t.ID, Attempt: attempt, Status: in.Status, Summary: in.Summary, File: in.File, Commit: in.Commit}
	return e.applyReport(ctx, t, r, out)
}

var reportingStates = []string{StDispatched, StWorking, StBlocked, StSendFailed, StTimedOut, StInterrupted}

func (e *Engine) recoverReport(ctx context.Context, t store.TaskRow) bool {
	if !in(t.State, reportingStates...) {
		return false
	}
	r, err := e.st.TaskReport(ctx, t, true)
	if err != nil {
		return false
	}
	var out []string
	if r.Status == "done" && r.Commit != "" {
		if run, err := e.st.Run(ctx, t.RunID); err == nil {
			if files, err := e.git.ChangedFiles(ctx, run.Branch, r.Commit); err == nil {
				out = e.git.OutOfScope(files, t.Scope)
			}
		}
	}
	result, err := e.applyReport(ctx, t, r, out)
	return err == nil && result.Accepted
}

func (e *Engine) applyReport(ctx context.Context, t store.TaskRow, in store.Report, out []string) (ReportResult, error) {
	note := ""
	if len(out) > 0 {
		note = "범위 밖 변경: " + strings.Join(head(out, 5), ", ")
	}
	var to string
	switch in.Status {
	case "done":
		to = StReported
	case "blocked":
		to, note = StBlocked, reportNote+in.Summary
	case "failed":
		to, note = StFailed, reportNote+in.Summary
	}
	set := map[string]any{"note": note}
	if to == StBlocked { // 보고한 차례를 기억해 두고 workerState가 다음 차례와 구분한다.
		wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if w, err := e.ownWorker(wctx, t); err == nil && w != nil {
			set["start_turn"] = w.Turn
		}
		cancel()
	}
	applied, err := e.st.ApplyReport(ctx, in, store.Change{From: reportingStates, To: to, Set: set,
		Data: map[string]any{"status": in.Status, "summary": in.Summary, "commit": in.Commit, "out_of_scope": out}})
	if errors.Is(err, store.ErrStale) {
		return ReportResult{State: t.State, Message: fmt.Sprintf("지금 상태(%s)에서는 보고를 받지 않습니다.", t.State)}, nil
	}
	if err != nil {
		return ReportResult{}, err
	}
	if !applied {
		return ReportResult{Accepted: true, Duplicate: true, State: t.State, Message: "이미 받은 보고입니다."}, nil
	}
	e.notify()
	e.Kick()
	if to != StBlocked {
		e.workerDone(t)
	}
	msg := "보고를 받았습니다."
	if to == StReported {
		msg = "보고를 받았습니다. 검사를 시작합니다."
	}
	return ReportResult{Accepted: true, State: to, Message: msg, OutScope: out}, nil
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
	cmd.WaitDelay = 2 * time.Second
	cancelCheckTree(cmd)
	hideConsole(cmd)
	b, err := cmd.CombinedOutput()
	if len(b) > 64<<10 {
		b = append([]byte("…(앞부분 잘림)\n"), b[len(b)-64<<10:]...)
	}
	if ctx.Err() == context.DeadlineExceeded {
		return string(b), false, fmt.Errorf("검사 시간 초과(%s)", timeout)
	}
	if ctx.Err() != nil {
		return string(b), false, ctx.Err()
	}
	return string(b), err == nil, err
}

// ---- 리뷰 ----

func (e *Engine) review(ctx context.Context, run store.Run, tasks []store.TaskRow) {
	reviewCtx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	var current []store.TaskRow
	for _, t := range tasks {
		if e.current(ctx, t) && t.State == StTested {
			current = append(current, t)
		}
	}
	if len(current) == 0 {
		return
	}
	tasks = current
	res, err := e.reviewTasks(reviewCtx, run, tasks)
	if reviewCtx.Err() != nil {
		err = reviewCtx.Err()
	}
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
		next := StWaitingUser
		if strings.TrimSpace(t.Check) == "" {
			note += " · 검사 명령 없음"
		}
		if len(t.Scope) == 0 {
			note += " · 파일 범위 미지정"
		}
		if r, rerr := e.completedReport(ctx, t); rerr == nil {
			warning := e.branchWarning(reviewCtx, t, r.Commit)
			note += warning
			if run.AutoMerge && warning == "" && err == nil && res.Verdict == "pass" && strings.TrimSpace(t.Check) != "" && len(t.Scope) > 0 {
				files, ferr := e.git.ChangedFiles(reviewCtx, run.Branch, r.Commit)
				if ferr == nil && len(files) > 0 && len(e.git.OutOfScope(files, t.Scope)) == 0 {
					next = StMerging
					note = "검사·리뷰 통과 · 실행 브랜치 자동 병합"
				} else {
					note += " · 변경 범위 직접 확인"
				}
			}
		}
		_, updateErr := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StTested}, Attempt: &t.Attempt, To: next, Set: map[string]any{"note": note},
			Data: map[string]any{"verdict": res.Verdict, "summary": res.Summary, "findings": mine, "auto_merge": next == StMerging}})
		if updateErr != nil {
			e.log.Printf("review task %d: %v", t.ID, updateErr)
		}
	}
}

func (e *Engine) reviewTasks(ctx context.Context, run store.Run, tasks []store.TaskRow) (ReviewResult, error) {
	var items []ReviewItem
	ids := map[int64]bool{}
	for _, t := range tasks {
		ids[t.ID] = true
		r, err := e.completedReport(ctx, t)
		if err != nil {
			return ReviewResult{}, err
		}
		item := ReviewItem{TaskID: t.ID, Title: t.Title, Spec: readFileLimit(t.SpecPath, 8000), Report: r.Summary + "\ncommit: " + r.Commit}
		if r.File != "" {
			item.Report += "\n\n" + readFileLimit(r.File, 4000)
		}
		item.DiffStat, err = e.git.DiffStat(ctx, run.Branch, r.Commit)
		if err != nil {
			return ReviewResult{}, err
		}
		var truncated bool
		item.Diff, truncated, err = e.git.Diff(ctx, run.Branch, r.Commit, 60<<10)
		if run.AutoMerge && truncated {
			return ReviewResult{}, errors.New("변경 내역이 리뷰 한도를 초과했습니다")
		}
		if err != nil {
			return ReviewResult{}, err
		}
		item.CheckOutput = tail(readFileLimit(e.checkOutputPath(t), 1<<20), 4000)
		items = append(items, item)
	}
	res, err := e.judge.Review(ctx, run.ID, items)
	if err != nil {
		return res, err
	}
	if !in(res.Verdict, "pass", "concerns") || (res.Verdict == "pass") != (len(res.Findings) == 0) {
		return res, errors.New("리뷰 결론과 지적 목록 불일치")
	}
	for _, f := range res.Findings {
		if !ids[f.TaskID] {
			return res, fmt.Errorf("리뷰 대상이 아닌 작업 %d", f.TaskID)
		}
	}
	return res, nil
}

func (e *Engine) branchWarning(ctx context.Context, t store.TaskRow, sha string) string {
	head, err := e.git.Head(ctx, t.Branch)
	if err != nil {
		return " (작업 브랜치 확인 실패)"
	}
	if head != sha {
		return " (작업 브랜치 변경됨, 보고 커밋 " + sha + "만 병합)"
	}
	return ""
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
	if t.Tries()+1 >= e.cfg.MaxAttempts {
		nt, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StWaitingUser, StConflict}, To: StFailed, Key: keyOr(key, "decide:", ""),
			Set: map[string]any{"note": "반려, 시도 한도 도달"}, Data: map[string]any{"decision": "reject", "comment": comment}})
		e.notify()
		return nt, staleMsg(err, t.State, "반려")
	}
	if !in(t.State, StWaitingUser, StConflict) {
		return t, staleMsg(store.ErrStale, t.State, "반려")
	}
	lang := e.language()
	path := e.feedbackPath(t.ID, t.Attempt+1)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return t, err
	}
	title := fmt.Sprintf("# 작업 %d 반려 의견", t.ID)
	if lang == "en" {
		title = fmt.Sprintf("# Feedback on task %d", t.ID)
	}
	if err := os.WriteFile(path, []byte(title+"\n\n"+strings.TrimSpace(comment)+"\n"), 0644); err != nil {
		return t, err
	}
	c := store.Change{From: []string{StWaitingUser, StConflict}, Key: keyOr(key, "decide:", ""), Data: map[string]any{"decision": "reject", "comment": comment}}
	return e.requestChanges(ctx, t, c, "rejected", lang)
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
	if !e.current(ctx, t) || t.State != StMerging {
		return
	}
	mergeCtx, cancel := context.WithTimeout(ctx, mergeTimeout)
	defer cancel()
	var res MergeOutcome
	var note string
	r, err := e.completedReport(mergeCtx, t)
	if err == nil {
		note = e.branchWarning(mergeCtx, t, r.Commit)
		if run.Branch == "" {
			err = errors.New("실행 브랜치 없음")
		} else {
			res, err = e.git.Merge(mergeCtx, e.runWorktree(run.ID), run.Branch, r.Commit, fmt.Sprintf("cera: 작업 %d %s", t.ID, t.Title))
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case err != nil:
		_, _ = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StMerging}, Attempt: &t.Attempt, To: StConflict, Set: map[string]any{"note": "병합 실패: " + err.Error()}})
	case res.Conflict:
		_, _ = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StMerging}, Attempt: &t.Attempt, To: StConflict,
			Set: map[string]any{"note": "병합 충돌: " + strings.Join(head(res.Files, 5), ", ")}, Data: map[string]any{"files": res.Files}})
	default:
		if _, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StMerging}, Attempt: &t.Attempt, To: StMerged, Set: map[string]any{"note": strings.TrimSpace(note)}, Data: map[string]any{"commit": res.Commit, "already": res.AlreadyMerged}}); err == nil {
			tt := t
			e.background(fmt.Sprintf("cleanup:%d", t.ID), func() { e.cleanupTask(context.WithoutCancel(ctx), tt) })
		}
	}
}

// cleanupTask는 병합된 작업의 작업자 터미널과 worktree를 정리한다. 브랜치는 남긴다.
// 커밋 안 된 변경이 남은 worktree는 지우지 않고 안내만 남긴다.
func (e *Engine) cleanupTask(ctx context.Context, t store.TaskRow) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if t.Terminal != "" {
		if err := e.stopWorker(ctx, t); err != nil {
			e.log.Printf("task %d stop worker: %v", t.ID, err)
		}
	}
	if t.Worktree == "" {
		return
	}
	if err := e.removeWorktree(ctx, t.Worktree, false); err != nil {
		e.mu.Lock()
		_, _ = e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StMerged}, Set: map[string]any{"note": "worktree를 지우지 못함(남은 변경 확인): " + err.Error()}})
		e.mu.Unlock()
	}
}

// ---- 전송 ----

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
	out, err := e.sendWorker(ctx, t, text)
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
	if r, err := e.completedReport(ctx, t); err == nil {
		t.Branch = r.Commit
	} else if !errors.Is(err, store.ErrNotFound) {
		return TaskDiff{}, err
	}
	// 병합 뒤에는 실행 브랜치가 작업 커밋을 품어 비교가 비므로, 병합 커밋의 첫 부모(병합 직전 실행 브랜치)와 비교한다.
	base := run.Branch
	if t.State == StMerged {
		base = e.mergedBase(ctx, t.ID, run)
	}
	var d TaskDiff
	if d.Files, err = e.git.ChangedFiles(ctx, base, t.Branch); err != nil {
		return d, err
	}
	d.Stat, _ = e.git.DiffStat(ctx, base, t.Branch)
	d.Diff, d.Truncated, err = e.git.Diff(ctx, base, t.Branch, 2<<20)
	return d, err
}

// mergedBase는 병합된 작업의 비교 기준이다: 병합 커밋^1, 없으면(이미 들어 있던 경우) 실행 시작 커밋.
func (e *Engine) mergedBase(ctx context.Context, taskID int64, run store.Run) string {
	evs, err := e.st.TaskEvents(ctx, taskID, 200)
	if err == nil {
		for _, ev := range evs {
			if ev.Type != "task."+StMerged {
				continue
			}
			var data struct {
				Commit  string `json:"commit"`
				Already bool   `json:"already"`
			}
			if json.Unmarshal(ev.Data, &data) == nil && data.Commit != "" && !data.Already {
				return data.Commit + "^1"
			}
			break
		}
	}
	if run.BaseCommit != "" {
		return run.BaseCommit
	}
	return run.Branch
}

// Hold는 작업자 목록을 알기 전까지 배정과 시간 초과 판단을 미룬다. Reconcile이 푼다.
// 재부팅 직후 hc보다 엔진이 먼저 떠도 멀쩡한 작업을 실패로 돌리지 않기 위해서다.
func (e *Engine) Hold() { e.held.Store(true) }

// Reconcile은 일하던 작업과 실제 작업자를 맞춘다. workers는 hc가 알려 준 이 프로젝트의 작업자 전부(끝난 것 포함).
func (e *Engine) Reconcile(ctx context.Context, workers []Worker) {
	known := map[string]Worker{}
	for _, w := range workers {
		known[w.Address] = w
	}
	runs, err := e.st.Runs(ctx, "running", "paused")
	if err != nil {
		return
	}
	for _, run := range runs {
		tasks, _ := e.st.RunTasks(ctx, run.ID)
		for _, t := range tasks {
			e.mu.Lock()
			recovered := e.recoverReport(ctx, t)
			e.mu.Unlock()
			if recovered || t.Terminal == "" || !in(t.State, StWorking, StBlocked, StDispatched) {
				continue
			}
			if w, ok := known[t.Terminal]; ok && w.Labels["cera.task"] == fmt.Sprint(t.ID) {
				e.OnWorker(ctx, w)
				continue
			}
			e.OnWorker(ctx, Worker{Address: t.Terminal, Lost: true, Labels: map[string]string{"cera.task": fmt.Sprint(t.ID)}})
		}
	}
	e.held.Store(false)
	e.Kick()
}

// Retry는 멈춘 작업(failed, send_failed, timed_out, interrupted, 막힘을 보고한 blocked)을 다음 시도로 다시 배정한다.
// 중단된 작업(interrupted)은 이전 대화를 이어 가고, 시도 한도와 모델 크기에는 세지 않는다.
// 남은 작업자 터미널은 끝내고, worktree와 브랜치(지금까지의 커밋)는 그대로 이어 쓴다.
// 시도 번호가 바뀌므로 배정 키도 바뀌어 새 작업자가 뜬다.
func (e *Engine) Retry(ctx context.Context, taskID int64, key string) (store.TaskRow, error) {
	e.mu.Lock()
	t, err := e.st.Task(ctx, taskID)
	if err != nil {
		e.mu.Unlock()
		return t, err
	}
	if key != "" {
		if done, _ := e.st.HasEvent(ctx, "retry:"+key); done {
			e.mu.Unlock()
			return t, nil
		}
	}
	if t.State == StLimited {
		defer e.mu.Unlock()
		return e.handoff(ctx, t, t.Agent, false, key)
	}
	retryable := []string{StFailed, StSendFailed, StTimedOut, StInterrupted}
	if reportedBlock(t) { // 작업자가 이미 끝났을 수 있어 막힘을 푼 뒤 다시 맡길 길을 남긴다.
		retryable = append(retryable, StBlocked)
	}
	if !in(t.State, retryable...) {
		e.mu.Unlock()
		return t, fmt.Errorf("작업 %d은 %s 상태라 다시 시도할 수 없습니다(실패·배정 실패·시간 초과·중단만)", t.ID, t.State)
	}
	next, note, resumes := t.Attempt+1, "다시 시도", t.Resumes
	session := "" // 실패한 작업은 새 대화로 시작한다
	if t.State == StInterrupted {
		note, resumes, session = "중단된 곳부터 이어서", resumes+1, t.SessionID
	}
	nt, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: retryable, Attempt: &t.Attempt, To: StReady, Key: keyOr(key, "retry:", ""),
		Set: map[string]any{"attempt": next, "terminal": "", "session_id": session, "dispatch_failures": 0, "work_started_ms": 0, "note": note,
			"resumes": resumes, "resume": t.State == StInterrupted},
		Data: map[string]any{"from": t.State, "attempt": next}})
	e.mu.Unlock()
	if err != nil {
		return t, staleMsg(err, t.State, "다시 시도")
	}
	if t.Terminal != "" {
		sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		if err := e.stopWorker(sctx, t); err != nil {
			e.log.Printf("task %d retry: stop old worker %s: %v", t.ID, t.Terminal, err)
		}
		cancel()
	}
	e.notify()
	e.Kick()
	return nt, nil
}
