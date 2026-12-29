package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // 순수 Go SQLite 드라이버
)

// Store는 프로젝트 하나의 저장소(<프로젝트>/.cera/cera.db)다. 데몬만 연다.
type Store struct {
	db  *sql.DB
	Dir string // .cera 폴더
}

// migrations[i]는 user_version i → i+1 이전이다. 스키마를 바꿀 때는 끝에 추가만 한다.
var migrations = []string{
	`
CREATE TABLE runs (
  id INTEGER PRIMARY KEY, goal TEXT NOT NULL, repo TEXT NOT NULL,
  base_commit TEXT, state TEXT NOT NULL,
  created_ms INTEGER NOT NULL, finished_ms INTEGER);

CREATE TABLE tasks (
  id INTEGER PRIMARY KEY, run_id INTEGER NOT NULL REFERENCES runs(id),
  title TEXT NOT NULL, spec_path TEXT NOT NULL,
  scope TEXT NOT NULL DEFAULT '[]', depends_on TEXT NOT NULL DEFAULT '[]',
  agent TEXT NOT NULL, state TEXT NOT NULL, attempt INTEGER NOT NULL DEFAULT 0,
  worktree TEXT, branch TEXT, terminal TEXT, session_id TEXT,
  updated_ms INTEGER NOT NULL);

CREATE TABLE events (
  seq INTEGER PRIMARY KEY AUTOINCREMENT, ms INTEGER NOT NULL,
  run_id INTEGER, task_id INTEGER,
  source TEXT NOT NULL, type TEXT NOT NULL,
  key TEXT,                                  -- 멱등성 키(intent/done 짝을 찾을 때)
  data TEXT NOT NULL DEFAULT '{}');
CREATE INDEX events_task ON events(task_id, seq);
CREATE INDEX events_key ON events(key) WHERE key IS NOT NULL;

CREATE TABLE messages (
  id TEXT PRIMARY KEY,                       -- 멱등성 키를 그대로 ID로 쓴다
  task_id INTEGER NOT NULL, ms INTEGER NOT NULL,
  sender TEXT NOT NULL, text TEXT NOT NULL,
  delivered TEXT NOT NULL, turn INTEGER);

CREATE TABLE reports (
  id INTEGER PRIMARY KEY, task_id INTEGER NOT NULL, attempt INTEGER NOT NULL, ms INTEGER NOT NULL,
  status TEXT NOT NULL, summary TEXT NOT NULL, file TEXT, commit_sha TEXT,
  UNIQUE(task_id, attempt, status, commit_sha));

CREATE TABLE judgments (
  id INTEGER PRIMARY KEY, run_id INTEGER, task_id INTEGER, ms INTEGER NOT NULL,
  kind TEXT NOT NULL, input_hash TEXT NOT NULL, model TEXT NOT NULL,
  input_path TEXT NOT NULL, output_path TEXT NOT NULL,
  verdict TEXT, duration_ms INTEGER,
  UNIQUE(kind, input_hash));

CREATE TABLE usage (
  id INTEGER PRIMARY KEY, run_id INTEGER, task_id INTEGER,
  role TEXT NOT NULL, source TEXT NOT NULL UNIQUE,
  model TEXT, input INTEGER, cache_write INTEGER, cache_read INTEGER, output INTEGER,
  cost_usd REAL, measured INTEGER NOT NULL);

CREATE TABLE results_cache (
  key TEXT PRIMARY KEY, exit_code INTEGER, output_path TEXT, ms INTEGER);

CREATE TABLE requests (                      -- 화면·CLI 쓰기 요청의 멱등성 기록
  key TEXT PRIMARY KEY, method TEXT NOT NULL, response TEXT NOT NULL, ms INTEGER NOT NULL);
`,
	`
-- v1에서 NULL로 중복 등록된 보고는 최초 기록을 남긴다.
DELETE FROM reports WHERE id NOT IN (
 SELECT MIN(id) FROM reports GROUP BY task_id, attempt, status, COALESCE(commit_sha, '')
);
CREATE UNIQUE INDEX reports_identity
 ON reports(task_id, attempt, status, COALESCE(commit_sha, ''));
`,
	`
-- 5단계 엔진: 계획 요약, 실행 브랜치, 작업 순번·검사 명령·시작 차례·안내문
ALTER TABLE runs ADD COLUMN summary TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN branch TEXT;
ALTER TABLE tasks ADD COLUMN seq INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN check_cmd TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN start_turn INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN note TEXT NOT NULL DEFAULT '';
CREATE INDEX tasks_run ON tasks(run_id, seq);
`,
	`
ALTER TABLE tasks ADD COLUMN spec_body TEXT;
ALTER TABLE tasks ADD COLUMN dispatch_failures INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN work_started_ms INTEGER NOT NULL DEFAULT 0;
UPDATE tasks SET work_started_ms = updated_ms WHERE state = 'working';
ALTER TABLE reports ADD COLUMN applied INTEGER NOT NULL DEFAULT 0;
UPDATE reports SET applied = 1 WHERE status IN ('done','failed') AND EXISTS (
 SELECT 1 FROM tasks WHERE tasks.id = reports.task_id AND (tasks.attempt != reports.attempt OR
 tasks.state NOT IN ('dispatched','working','blocked','send_failed','timed_out'))
);
UPDATE reports SET applied = 1 WHERE status = 'blocked' AND EXISTS (
 SELECT 1 FROM events WHERE events.task_id = reports.task_id AND events.type = 'task.blocked' AND events.ms >= reports.ms
);
-- 이전 버전은 pending 저장 직후 바로 보냈으므로 전송 여부를 알 수 없다.
UPDATE messages SET delivered='unknown' WHERE sender='engine' AND delivered='pending';
`,
	`
-- 작업 크기(계획이 정함)와 실제로 띄운 모델 표시.
ALTER TABLE tasks ADD COLUMN size TEXT NOT NULL DEFAULT 'medium';
ALTER TABLE tasks ADD COLUMN model TEXT NOT NULL DEFAULT '';
`,
	`
-- 실행을 시작한 브랜치(합칠 대상)와 합친 기록.
ALTER TABLE runs ADD COLUMN base_branch TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN landed_into TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN landed_commit TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN landed_ms INTEGER NOT NULL DEFAULT 0;
`,
	`
ALTER TABLE runs ADD COLUMN auto_merge INTEGER NOT NULL DEFAULT 0 CHECK(auto_merge IN (0,1));
`,
	`
-- 목표를 다듬은 대화의 ID. 계획을 세우면 그 실행에 사용량을 붙인다.
ALTER TABLE judgments ADD COLUMN chat TEXT NOT NULL DEFAULT '';
`,
	`
-- 중단된 작업을 이어서 한 횟수(시도 한도와 모델 크기에서 뺀다)와, 다음 배정에서 이전 대화를 이어 갈지.
ALTER TABLE tasks ADD COLUMN resumes INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN resume INTEGER NOT NULL DEFAULT 0;
`,
	`
-- 큰 목표와 단계. 실행은 단계 하나에 연결될 수 있다(0이면 따로 맡긴 실행).
CREATE TABLE goals (
  id INTEGER PRIMARY KEY, title TEXT NOT NULL, goal TEXT NOT NULL, summary TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL, tokens INTEGER NOT NULL DEFAULT 0, created_ms INTEGER NOT NULL);
CREATE TABLE stages (
  id INTEGER PRIMARY KEY, goal_id INTEGER NOT NULL REFERENCES goals(id), seq INTEGER NOT NULL,
  title TEXT NOT NULL, goal TEXT NOT NULL, done_when TEXT NOT NULL DEFAULT '', depends_on TEXT NOT NULL DEFAULT '[]',
  result TEXT NOT NULL DEFAULT '', done_ms INTEGER NOT NULL DEFAULT 0);
CREATE INDEX stages_goal ON stages(goal_id, seq);
ALTER TABLE runs ADD COLUMN stage_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX runs_stage ON runs(stage_id);
`,
	`
-- 목록에서 치운 시각(0이면 보인다). 기록은 지우지 않는다.
ALTER TABLE runs ADD COLUMN archived_ms INTEGER NOT NULL DEFAULT 0;
`,
	`
-- 계획 판단이 제안한 새 브랜치 이름(없으면 빈 값).
ALTER TABLE runs ADD COLUMN branch_suggestion TEXT NOT NULL DEFAULT '';
`,
}

// Open은 dir(.cera 폴더)을 만들고 DB를 열어 최신 스키마로 올린다.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	path := url.URL{Path: filepath.ToSlash(filepath.Join(dir, "cera.db"))}
	dsn := "file:" + path.EscapedPath() +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // 쓰는 쪽은 데몬 하나뿐이다. 연결 하나로 순서를 보장한다
	s := &Store{db: db, Dir: dir}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Version은 현재 스키마 버전이다.
func (s *Store) Version() (int, error) {
	var v int
	err := s.db.QueryRow("PRAGMA user_version").Scan(&v)
	return v, err
}

func (s *Store) migrate() error {
	v, err := s.Version()
	if err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("store: database version %d is newer than this cera (%d)", v, len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("store: migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func nowMs() int64 { return time.Now().UnixMilli() }

// Event는 events 표의 한 줄이다.
type Event struct {
	Seq    int64           `json:"seq"`
	Ms     int64           `json:"ms"`
	RunID  *int64          `json:"run_id,omitempty"`
	TaskID *int64          `json:"task_id,omitempty"`
	Source string          `json:"source"`
	Type   string          `json:"type"`
	Key    string          `json:"key,omitempty"`
	Data   json.RawMessage `json:"data"`
}

// AppendEvent는 추가만 하는 기록에 한 줄을 넣고 seq를 돌려준다.
func (s *Store) AppendEvent(ctx context.Context, e Event) (Event, error) {
	if e.Ms == 0 {
		e.Ms = nowMs()
	}
	if len(e.Data) == 0 {
		e.Data = json.RawMessage("{}")
	}
	var key any
	if e.Key != "" {
		key = e.Key
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO events(ms, run_id, task_id, source, type, key, data) VALUES(?,?,?,?,?,?,?)`,
		e.Ms, e.RunID, e.TaskID, e.Source, e.Type, key, string(e.Data))
	if err != nil {
		return e, err
	}
	e.Seq, err = res.LastInsertId()
	return e, err
}

// EventsSince는 seq 이후의 기록을 최대 limit개 돌려준다.
func (s *Store) EventsSince(ctx context.Context, seq int64, limit int) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq, ms, run_id, task_id, source, type, COALESCE(key,''), data FROM events WHERE seq > ? ORDER BY seq LIMIT ?`, seq, limit)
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
		out = append(out, e)
	}
	return out, rows.Err()
}

// LastSeq는 마지막 기록 번호다(없으면 0).
func (s *Store) LastSeq(ctx context.Context) (int64, error) {
	var seq sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(seq) FROM events`).Scan(&seq)
	return seq.Int64, err
}

// ErrDuplicate는 같은 멱등성 키의 요청이 이미 처리됐을 때 돌려준다. 앞의 응답이 함께 온다.
var ErrDuplicate = errors.New("store: duplicate request")

// Request는 멱등성 키로 이미 처리된 요청의 응답을 찾는다.
func (s *Store) Request(ctx context.Context, key string) (json.RawMessage, bool, error) {
	var resp string
	err := s.db.QueryRowContext(ctx, `SELECT response FROM requests WHERE key = ?`, key).Scan(&resp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return json.RawMessage(resp), err == nil, err
}

// SaveRequest는 처리한 요청의 응답을 키와 함께 남긴다. 같은 키가 이미 있으면 ErrDuplicate.
func (s *Store) SaveRequest(ctx context.Context, key, method string, response any) error {
	b, err := json.Marshal(response)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO requests(key, method, response, ms) VALUES(?,?,?,?) ON CONFLICT(key) DO NOTHING`, key, method, string(b), nowMs())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrDuplicate
	}
	return nil
}

// Task는 tasks 표의 한 줄 중 화면과 CLI가 쓰는 부분이다.
type Task struct {
	ID       int64  `json:"id"`
	RunID    int64  `json:"run_id"`
	Title    string `json:"title"`
	Agent    string `json:"agent"`
	State    string `json:"state"`
	Attempt  int    `json:"attempt"`
	Terminal string `json:"terminal,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Updated  int64  `json:"updated_ms"`
}

// Tasks는 진행 중이거나 최근 실행의 작업을 돌려준다.
func (s *Store) Tasks(ctx context.Context) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, run_id, title, agent, state, attempt, COALESCE(terminal,''), COALESCE(branch,''), updated_ms FROM tasks ORDER BY run_id DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		var t Task
		if err := rows.Scan(&t.ID, &t.RunID, &t.Title, &t.Agent, &t.State, &t.Attempt, &t.Terminal, &t.Branch, &t.Updated); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
