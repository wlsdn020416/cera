package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// 엔진이 쓰는 실행·작업 기록. 상태 전이는 모두 조건부 UPDATE + 이벤트 한 줄을 한 트랜잭션으로 쓴다(설계 5장, 8A).

// ErrStale은 조건부 전이에서 현재 상태가 기대와 달라 아무것도 바꾸지 않았을 때 돌려준다.
var ErrStale = errors.New("store: state changed")

// ErrNotFound는 실행이나 작업이 없을 때 돌려준다.
var ErrNotFound = errors.New("store: not found")

// Run은 runs 표의 한 줄이다.
type Run struct {
	AutoMerge  bool   `json:"auto_merge"`
	ID         int64  `json:"id"`
	Goal       string `json:"goal"`
	Title      string `json:"title"` // Goal에서 만든 표시용 제목(RunTitle). 저장하지 않는다
	Summary    string `json:"summary"`
	Repo       string `json:"repo"`
	BaseCommit string `json:"base_commit,omitempty"`
	Branch     string `json:"branch,omitempty"`
	State      string `json:"state"` // draft, queued, running, paused, done, cancelled
	CreatedMs  int64  `json:"created_ms"`
	FinishedMs int64  `json:"finished_ms,omitempty"`
	// BaseBranch는 결과를 합칠 브랜치다: 고르거나 새로 만든 브랜치, 고르지 않았으면 처음 시작할 때 체크아웃돼 있던 브랜치.
	// 예전 실행과 분리된 HEAD에서 시작한 실행은 빈 값.
	BaseBranch string `json:"base_branch,omitempty"`
	// BranchSuggestion은 계획이 제안한 새 브랜치 이름 원본이다. 화면에는 겹침을 피한 이름을 따로 준다.
	BranchSuggestion string `json:"-"`
	// Landed*는 결과를 대상 브랜치에 합친 기록이다.
	LandedInto   string `json:"landed_into,omitempty"`
	LandedCommit string `json:"landed_commit,omitempty"`
	LandedMs     int64  `json:"landed_ms,omitempty"`
	ArchivedMs   int64  `json:"archived_ms,omitempty"` // 목록에서 치운 시각
}

// TaskRow는 tasks 표의 한 줄 전체다.
type TaskRow struct {
	ID               int64    `json:"id"`
	RunID            int64    `json:"run_id"`
	Seq              int      `json:"seq"`
	Title            string   `json:"title"`
	SpecBody         *string  `json:"spec,omitempty"`
	DispatchFailures int      `json:"-"`
	WorkStarted      int64    `json:"-"`
	SpecPath         string   `json:"spec_path"`
	Scope            []string `json:"scope"`
	DependsOn        []int64  `json:"depends_on"` // 작업 ID
	Agent            string   `json:"agent"`
	Check            string   `json:"check,omitempty"`
	Size             string   `json:"size"`            // small | medium | large (계획이 정함)
	Model            string   `json:"model,omitempty"` // 마지막으로 띄운 작업자의 모델 표시
	State            string   `json:"state"`
	Attempt          int      `json:"attempt"`
	Resumes          int      `json:"resumes,omitempty"` // 중단 뒤 이어서 한 횟수. 시도 번호에는 들어가지만 실패로 세지 않는다
	Resume           bool     `json:"-"`                 // 다음 배정에서 이전 대화를 이어 간다
	Worktree         string   `json:"worktree,omitempty"`
	Branch           string   `json:"branch,omitempty"`
	Terminal         string   `json:"terminal,omitempty"`
	SessionID        string   `json:"session_id,omitempty"`
	StartTurn        uint64   `json:"start_turn"`
	Note             string   `json:"note,omitempty"`
	Updated          int64    `json:"updated_ms"`
	ReportedBlock    bool     `json:"reported_block,omitempty"` // 작업자가 막힘을 보고함(터미널에서 답을 기다리는 막힘은 false). 읽을 때 정한다
}

// ReportNote는 작업자가 직접 보고한 사유 앞에 붙는다. 승인 대기 같은 터미널 상태의 막힘과 구분하는 데도 쓴다.
const ReportNote = "작업자 보고: "

// Sizes는 작업 크기 순서다(작은 것부터).
var Sizes = []string{"small", "medium", "large"}

// NormSize는 알 수 없는 크기를 medium으로 맞춘다.
func NormSize(s string) string {
	for _, v := range Sizes {
		if s == v {
			return s
		}
	}
	return "medium"
}

// NewTask는 CreateRun에 넘기는 작업 초안이다. DependsOn은 같은 계획 안의 순번(1부터).
type NewTask struct {
	Title     string
	Spec      string // 지시 파일에 쓸 본문(엔진이 파일로 쓴다)
	Scope     []string
	DependsOn []int
	Agent     string
	Check     string
	Size      string // small | medium | large, 비면 medium
}

// CreateRun은 계획 초안(draft 실행과 planned 작업들)을 한 번에 만든다. specPath(id)는 작업 ID로 지시 파일 경로를 만든다.
func (s *Store) CreateRun(ctx context.Context, goal, summary, repo string, tasks []NewTask, specPath func(int64) string) (Run, []TaskRow, error) {
	deps := make([][]int, len(tasks))
	for i, t := range tasks {
		deps[i] = t.DependsOn
	}
	if err := ValidateDependencies(deps); err != nil {
		return Run{}, nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, nil, err
	}
	defer tx.Rollback()
	ms := nowMs()
	res, err := tx.ExecContext(ctx, `INSERT INTO runs(goal, summary, repo, state, created_ms) VALUES(?,?,?,?,?)`, goal, summary, repo, "draft", ms)
	if err != nil {
		return Run{}, nil, err
	}
	runID, _ := res.LastInsertId()
	ids := make([]int64, len(tasks))
	for i, t := range tasks {
		scope, _ := json.Marshal(nonNil(t.Scope))
		res, err := tx.ExecContext(ctx, `INSERT INTO tasks(run_id, seq, title, spec_path, spec_body, scope, agent, check_cmd, size, state, updated_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			runID, i+1, t.Title, "", t.Spec, string(scope), t.Agent, t.Check, NormSize(t.Size), "planned", ms)
		if err != nil {
			return Run{}, nil, err
		}
		ids[i], _ = res.LastInsertId()
	}
	for i, t := range tasks {
		deps := []int64{}
		for _, d := range t.DependsOn {
			deps = append(deps, ids[d-1])
		}
		b, _ := json.Marshal(deps)
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET depends_on = ?, spec_path = ? WHERE id = ?`, string(b), specPath(ids[i]), ids[i]); err != nil {
			return Run{}, nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO events(ms, run_id, source, type, key, data) VALUES(?,?,?,?,?,?)`, ms, runID, "engine", "run.created", fmt.Sprintf("run:%d/created", runID), `{}`); err != nil {
		return Run{}, nil, err
	}
	if err := tx.Commit(); err != nil {
		return Run{}, nil, err
	}
	run, err := s.Run(ctx, runID)
	if err != nil {
		return Run{}, nil, err
	}
	rows, err := s.RunTasks(ctx, runID)
	return run, rows, err
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

const runCols = `id, goal, summary, repo, COALESCE(base_commit,''), COALESCE(branch,''), state, created_ms, COALESCE(finished_ms,0), base_branch, landed_into, landed_commit, landed_ms, auto_merge, archived_ms, branch_suggestion`

func scanRun(sc interface{ Scan(...any) error }) (Run, error) {
	var r Run
	err := sc.Scan(&r.ID, &r.Goal, &r.Summary, &r.Repo, &r.BaseCommit, &r.Branch, &r.State, &r.CreatedMs, &r.FinishedMs, &r.BaseBranch, &r.LandedInto, &r.LandedCommit, &r.LandedMs, &r.AutoMerge, &r.ArchivedMs, &r.BranchSuggestion)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	r.Title = RunTitle(r.Goal)
	return r, err
}

// Run은 실행 하나를 돌려준다.
func (s *Store) Run(ctx context.Context, id int64) (Run, error) {
	return scanRun(s.db.QueryRowContext(ctx, `SELECT `+runCols+` FROM runs WHERE id = ?`, id))
}

// Runs는 실행 목록을 최근 것부터 돌려준다. states가 있으면 그 상태만.
func (s *Store) Runs(ctx context.Context, states ...string) ([]Run, error) {
	q := `SELECT ` + runCols + ` FROM runs`
	args := []any{}
	if len(states) > 0 {
		q += ` WHERE state IN (` + strings.TrimSuffix(strings.Repeat("?,", len(states)), ",") + `)`
		for _, st := range states {
			args = append(args, st)
		}
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetRun은 실행 상태를 from 중 하나일 때만 to로 바꾸고 이벤트를 남긴다. fields는 함께 바꿀 열(base_commit, branch, finished_ms).
func (s *Store) SetRun(ctx context.Context, id int64, from []string, to string, fields map[string]any, data any) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		set, args := "state = ?", []any{to}
		for _, col := range []string{"base_commit", "branch", "finished_ms", "summary", "base_branch", "auto_merge"} {
			if v, ok := fields[col]; ok {
				set += ", " + col + " = ?"
				args = append(args, v)
			}
		}
		q := `UPDATE runs SET ` + set + ` WHERE id = ?`
		args = append(args, id)
		if len(from) > 0 {
			q += ` AND state IN (` + strings.TrimSuffix(strings.Repeat("?,", len(from)), ",") + `)`
			for _, f := range from {
				args = append(args, f)
			}
		}
		res, err := tx.ExecContext(ctx, q, args...)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrStale
		}
		return insertEvent(tx, ctx, &id, nil, "engine", "run."+to, "", data)
	})
}

// SetBranchSuggestion은 계획이 제안한 브랜치 이름을 남긴다.
func (s *Store) SetBranchSuggestion(ctx context.Context, id int64, name string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET branch_suggestion = ? WHERE id = ?`, name, id)
	return err
}

// MarkLanded는 실행 결과를 대상 브랜치에 합친 기록을 남긴다(run.landed 이벤트). 이미 기록돼 있으면 ErrStale.
func (s *Store) MarkLanded(ctx context.Context, id int64, into, commit string, data any) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE runs SET landed_into = ?, landed_commit = ?, landed_ms = ? WHERE id = ? AND landed_commit = ''`,
			into, commit, time.Now().UnixMilli(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrStale
		}
		return insertEvent(tx, ctx, &id, nil, "engine", "run.landed", "", data)
	})
}

// ArchiveRuns는 실행을 목록에서 치우거나 되돌린다. 기록은 그대로 남는다.
// 진행 중이거나(멈췄어도 도는 작업이 있으면 포함) 모두 마치고 아직 합치지 않은 실행이 섞여 있으면 하나도 치우지 않고 ErrStale.
func (s *Store) ArchiveRuns(ctx context.Context, ids []int64, archived bool) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		q, ms := `UPDATE runs SET archived_ms = ? WHERE id = ?`, int64(0)
		if archived {
			q += ` AND (state IN ('draft','cancelled') OR landed_commit != '' OR (state = 'paused' AND NOT EXISTS (
				SELECT 1 FROM tasks WHERE run_id = runs.id AND state IN ('dispatched','working','testing','merging'))))`
			ms = time.Now().UnixMilli()
		}
		for _, id := range ids {
			res, err := tx.ExecContext(ctx, q, ms, id)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrStale
			}
		}
		return nil
	})
}

const taskCols = `id, run_id, seq, title, spec_path, scope, depends_on, agent, check_cmd, state, attempt,
 COALESCE(worktree,''), COALESCE(branch,''), COALESCE(terminal,''), COALESCE(session_id,''), start_turn, note, updated_ms, spec_body, dispatch_failures, work_started_ms, size, model, resumes, resume`

// Tries는 중단을 뺀 시도 번호다(0부터). 시도 한도와 모델 크기는 이 값으로 정한다.
func (t TaskRow) Tries() int { return max(t.Attempt-t.Resumes, 0) }

func scanTask(sc interface{ Scan(...any) error }) (TaskRow, error) {
	var t TaskRow
	var scope, deps string
	err := sc.Scan(&t.ID, &t.RunID, &t.Seq, &t.Title, &t.SpecPath, &scope, &deps, &t.Agent, &t.Check, &t.State, &t.Attempt,
		&t.Worktree, &t.Branch, &t.Terminal, &t.SessionID, &t.StartTurn, &t.Note, &t.Updated, &t.SpecBody, &t.DispatchFailures, &t.WorkStarted, &t.Size, &t.Model, &t.Resumes, &t.Resume)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	t.ReportedBlock = t.State == "blocked" && strings.HasPrefix(t.Note, ReportNote)
	_ = json.Unmarshal([]byte(scope), &t.Scope)
	_ = json.Unmarshal([]byte(deps), &t.DependsOn)
	if t.Scope == nil {
		t.Scope = []string{}
	}
	if t.DependsOn == nil {
		t.DependsOn = []int64{}
	}
	return t, nil
}

// Task는 작업 하나를 돌려준다.
func (s *Store) Task(ctx context.Context, id int64) (TaskRow, error) {
	return scanTask(s.db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE id = ?`, id))
}

// RunTasks는 실행의 작업을 순번대로 돌려준다.
func (s *Store) RunTasks(ctx context.Context, runID int64) ([]TaskRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE run_id = ? ORDER BY seq`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TaskRow
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CountTasks는 프로젝트 전체에서 해당 상태인 작업 수를 센다. 멈춘 실행의 작업자도 포함한다.
func (s *Store) CountTasks(ctx context.Context, states ...string) (int, error) {
	args := make([]any, len(states))
	for i, state := range states {
		args[i] = state
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE state IN (`+
		strings.TrimSuffix(strings.Repeat("?,", len(states)), ",")+`)`, args...).Scan(&n)
	return n, err
}

// CountNoted는 해당 상태이면서 note가 prefix로 시작하는 작업 수를 센다.
func (s *Store) CountNoted(ctx context.Context, state, prefix string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE state = ? AND substr(note, 1, length(?)) = ?`, state, prefix, prefix).Scan(&n)
	return n, err
}

// TaskByTerminal은 hc 터미널 주소로 작업을 찾는다(가장 최근 것).
func (s *Store) TaskByTerminal(ctx context.Context, terminal string) (TaskRow, error) {
	return scanTask(s.db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE terminal = ? ORDER BY id DESC LIMIT 1`, terminal))
}

// Change는 작업 전이 하나다. From이 비면 상태를 보지 않는다(필드만 바꿀 때는 To도 비운다).
type Change struct {
	Attempt *int     // 지정하면 같은 시도에서만 전이한다.
	Message *Message // 상태 전이와 함께 저장할 엔진 메시지
	From    []string
	To      string
	Set     map[string]any // attempt, worktree, branch, terminal, session_id, start_turn, note
	Type    string         // 이벤트 종류(비면 "task."+To)
	Key     string         // 멱등성 키(intent/done 짝)
	Data    any
}

var taskSettable = []string{"dispatch_failures", "work_started_ms", "attempt", "worktree", "branch", "terminal", "session_id", "start_turn", "note", "agent", "model", "resumes", "resume"}

// UpdateTask는 조건부 전이를 한 트랜잭션으로 한다. 상태가 기대와 다르면 ErrStale.
func (s *Store) UpdateTask(ctx context.Context, id int64, c Change) (TaskRow, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error { return changeTask(ctx, tx, id, c) })
	if err != nil {
		return TaskRow{}, err
	}
	return s.Task(ctx, id)
}

func changeTask(ctx context.Context, tx *sql.Tx, id int64, c Change) error {
	var runID int64
	set, args := "updated_ms = ?", []any{nowMs()}
	if c.To != "" {
		set += ", state = ?"
		args = append(args, c.To)
	}
	for _, col := range taskSettable {
		if v, ok := c.Set[col]; ok {
			set += ", " + col + " = ?"
			args = append(args, v)
		}
	}
	q := `UPDATE tasks SET ` + set + ` WHERE id = ?`
	args = append(args, id)
	if c.Attempt != nil {
		q += " AND attempt = ?"
		args = append(args, *c.Attempt)
	}
	if len(c.From) > 0 {
		q += ` AND state IN (` + strings.TrimSuffix(strings.Repeat("?,", len(c.From)), ",") + `)`
		for _, f := range c.From {
			args = append(args, f)
		}
	}
	res, err := tx.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if err := tx.QueryRowContext(ctx, `SELECT run_id FROM tasks WHERE id = ?`, id).Scan(&runID); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return ErrStale
	}
	if err := tx.QueryRowContext(ctx, `SELECT run_id FROM tasks WHERE id = ?`, id).Scan(&runID); err != nil {
		return err
	}
	typ := c.Type
	if typ == "" {
		typ = "task." + c.To
		if c.To == "" {
			typ = "task.update"
		}
	}
	if c.Message != nil {
		m := c.Message
		if _, err := tx.ExecContext(ctx, `INSERT INTO messages(id,task_id,ms,sender,text,delivered) VALUES(?,?,?,'engine',?,'pending')`, m.ID, id, nowMs(), m.Text); err != nil {
			return err
		}
	}
	return insertEvent(tx, ctx, &runID, &id, "engine", typ, c.Key, c.Data)
}

// HasEvent는 멱등성 키를 가진 이벤트가 있는지 본다(intent/done 확인).
func (s *Store) HasEvent(ctx context.Context, key string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE key = ?`, key).Scan(&n)
	return n > 0, err
}

// TaskEvents는 작업의 기록을 오래된 것부터 돌려준다.
func (s *Store) TaskEvents(ctx context.Context, taskID int64, limit int) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq, ms, run_id, task_id, source, type, COALESCE(key,''), data FROM events WHERE task_id = ? ORDER BY seq DESC LIMIT ?`, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var data string
		if err := rows.Scan(&e.Seq, &e.Ms, &e.RunID, &e.TaskID, &e.Source, &e.Type, &e.Key, &data); err != nil {
			return nil, err
		}
		e.Data = json.RawMessage(data)
		out = append([]Event{e}, out...)
	}
	return out, rows.Err()
}

// Report는 reports 표의 한 줄이다.
type Report struct {
	ID      int64  `json:"id"`
	TaskID  int64  `json:"task_id"`
	Attempt int    `json:"attempt"`
	Ms      int64  `json:"ms"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
	File    string `json:"file,omitempty"`
	Commit  string `json:"commit,omitempty"`
}

// AddReport는 보고를 남긴다. 같은 (작업, 시도, 상태, 커밋)이 이미 있으면 inserted=false(중복 보고).
func (s *Store) AddReport(ctx context.Context, r Report) (inserted bool, err error) {
	return insertReport(ctx, s.db, r)
}
func insertReport(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, r Report) (bool, error) {
	res, err := db.ExecContext(ctx, `INSERT INTO reports(task_id, attempt, ms, status, summary, file, commit_sha) VALUES(?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`,
		r.TaskID, r.Attempt, nowMs(), r.Status, r.Summary, nullStr(r.File), nullStr(r.Commit))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// Reports는 작업의 보고를 오래된 것부터 돌려준다.
func (s *Store) Reports(ctx context.Context, taskID int64) ([]Report, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, task_id, attempt, ms, status, summary, COALESCE(file,''), COALESCE(commit_sha,'') FROM reports WHERE task_id = ? ORDER BY id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Report
	for rows.Next() {
		var r Report
		if err := rows.Scan(&r.ID, &r.TaskID, &r.Attempt, &r.Ms, &r.Status, &r.Summary, &r.File, &r.Commit); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Message는 messages 표의 한 줄이다.
type Message struct {
	ID        string `json:"id"`
	TaskID    int64  `json:"task_id"`
	Ms        int64  `json:"ms"`
	Sender    string `json:"sender"` // engine, user
	Text      string `json:"text"`
	Delivered string `json:"delivered"` // pending, started, pasted, failed, unknown
	Turn      uint64 `json:"turn"`
}

// AddMessage는 메시지를 pending으로 남긴다(intent). 같은 ID가 있으면 기존 것을 돌려주고 inserted=false.
func (s *Store) AddMessage(ctx context.Context, m Message) (Message, bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO messages(id, task_id, ms, sender, text, delivered) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`,
		m.ID, m.TaskID, nowMs(), m.Sender, m.Text, "pending")
	if err != nil {
		return m, false, err
	}
	n, _ := res.RowsAffected()
	var out Message
	var turn sql.NullInt64
	err = s.db.QueryRowContext(ctx, `SELECT id, task_id, ms, sender, text, delivered, turn FROM messages WHERE id = ?`, m.ID).
		Scan(&out.ID, &out.TaskID, &out.Ms, &out.Sender, &out.Text, &out.Delivered, &turn)
	out.Turn = uint64(turn.Int64)
	return out, n > 0, err
}

// SetMessage는 전송 결과를 남긴다(done).
func (s *Store) SetMessage(ctx context.Context, id, delivered string, turn uint64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE messages SET delivered = ?, turn = ? WHERE id = ?`, delivered, turn, id)
	return err
}

// Messages는 작업의 메시지를 오래된 것부터 돌려준다.
func (s *Store) Messages(ctx context.Context, taskID int64) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, task_id, ms, sender, text, delivered, COALESCE(turn,0) FROM messages WHERE task_id = ? ORDER BY ms`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.TaskID, &m.Ms, &m.Sender, &m.Text, &m.Delivered, &m.Turn); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func insertEvent(tx *sql.Tx, ctx context.Context, runID, taskID *int64, source, typ, key string, data any) error {
	b := []byte("{}")
	if data != nil {
		var err error
		if b, err = json.Marshal(data); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO events(ms, run_id, task_id, source, type, key, data) VALUES(?,?,?,?,?,?,?)`,
		nowMs(), runID, taskID, source, typ, nullStr(key), string(b))
	return err
}

// IsHandoff distinguishes a fresh provider session from a machine restart.
// In particular, a Codex session found by worktree may belong to an older attempt.
func (s *Store) IsHandoff(ctx context.Context, t TaskRow) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM events WHERE task_id=? AND type IN ('task.switched','task.limit_retry') AND json_extract(data,'$.attempt')=?)`, t.ID, t.Attempt).Scan(&found)
	return found, err
}
