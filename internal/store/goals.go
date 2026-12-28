package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// 큰 목표: 여러 실행에 걸친 일을 단계로 나눠 추적한다. 단계를 작업으로 쪼개는 것은 그 단계를 시작할 때 한다.

// Goal은 큰 목표다.
type Goal struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Goal      string `json:"goal"`
	Summary   string `json:"summary"`
	State     string `json:"state"`  // draft(단계 확인 전), active, archived
	Tokens    int64  `json:"tokens"` // 단계를 설계하는 데 쓴 토큰
	CreatedMs int64  `json:"created_ms"`
}

// Stage는 큰 목표의 단계다.
type Stage struct {
	ID        int64   `json:"id"`
	GoalID    int64   `json:"goal_id"`
	Seq       int     `json:"seq"`
	Title     string  `json:"title"`
	Goal      string  `json:"goal"`
	DoneWhen  string  `json:"done_when"`
	DependsOn []int64 `json:"depends_on"` // 단계 ID
	Result    string  `json:"result"`     // 끝났을 때의 요약. 다음 단계를 계획할 때 넘긴다
	DoneMs    int64   `json:"done_ms"`    // 0이면 아직
}

// StageInput은 저장할 단계 하나다. ID가 0이면 새 단계, DependsOn은 목록 순번(1부터)이다.
type StageInput struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Goal      string `json:"goal"`
	DoneWhen  string `json:"done_when"`
	DependsOn []int  `json:"depends_on"`
}

// StageRun은 단계에 연결된 실행의 진행 상황이다.
type StageRun struct {
	ID       int64  `json:"id"`
	StageID  int64  `json:"stage_id"`
	State    string `json:"state"`
	Tasks    int    `json:"tasks"`
	Merged   int    `json:"merged"`
	Waiting  int    `json:"waiting"` // 사람의 확인이 필요한 작업
	Landed   bool   `json:"landed"`  // 시작 브랜치에 합쳤는지
	Summary  string `json:"summary"`
	TokenSum int64  `json:"tokens"`
}

const maxStages = 12

// CheckStages는 단계 목록을 검사한다. 먼저 끝낼 단계는 목록에서 앞에 있어야 한다.
func CheckStages(stages []StageInput) error {
	if len(stages) == 0 || len(stages) > maxStages {
		return fmt.Errorf("단계는 1개부터 %d개까지 둘 수 있습니다", maxStages)
	}
	for i, s := range stages {
		if strings.TrimSpace(s.Title) == "" || strings.TrimSpace(s.Goal) == "" {
			return fmt.Errorf("%d단계의 이름과 목표를 적어 주세요", i+1)
		}
		for _, d := range s.DependsOn {
			if d < 1 || d > i {
				return fmt.Errorf("%d단계보다 먼저 끝낼 단계는 앞에 있어야 합니다", i+1)
			}
		}
	}
	return nil
}

// CreateGoal은 단계 설계 결과를 초안으로 저장한다.
func (s *Store) CreateGoal(ctx context.Context, g Goal, stages []StageInput) (int64, error) {
	if err := CheckStages(stages); err != nil {
		return 0, err
	}
	var id int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO goals(title, goal, summary, state, tokens, created_ms) VALUES(?,?,?,'draft',?,?)`,
			g.Title, g.Goal, g.Summary, g.Tokens, nowMs())
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		return writeStages(ctx, tx, id, stages)
	})
	return id, err
}

func writeStages(ctx context.Context, tx *sql.Tx, goal int64, stages []StageInput) error {
	ids := make([]int64, len(stages))
	for i, st := range stages {
		title, text, done := strings.TrimSpace(st.Title), strings.TrimSpace(st.Goal), strings.TrimSpace(st.DoneWhen)
		if st.ID == 0 {
			res, err := tx.ExecContext(ctx, `INSERT INTO stages(goal_id, seq, title, goal, done_when) VALUES(?,?,?,?,?)`, goal, i+1, title, text, done)
			if err != nil {
				return err
			}
			if ids[i], err = res.LastInsertId(); err != nil {
				return err
			}
			continue
		}
		ids[i] = st.ID
		if _, err := tx.ExecContext(ctx, `UPDATE stages SET seq=?, title=?, goal=?, done_when=? WHERE id=? AND goal_id=?`, i+1, title, text, done, st.ID, goal); err != nil {
			return err
		}
	}
	for i, st := range stages {
		deps := []int64{}
		for _, d := range st.DependsOn {
			deps = append(deps, ids[d-1])
		}
		b, _ := json.Marshal(deps)
		if _, err := tx.ExecContext(ctx, `UPDATE stages SET depends_on=? WHERE id=?`, string(b), ids[i]); err != nil {
			return err
		}
	}
	return nil
}

// SaveStages는 고친 단계 목록 전체를 저장하고 목표를 확정한다. 실행이 연결됐거나 끝난 단계는 뺄 수 없다.
func (s *Store) SaveStages(ctx context.Context, goal int64, title string, stages []StageInput) error {
	if err := CheckStages(stages); err != nil {
		return err
	}
	if strings.TrimSpace(title) == "" {
		return errors.New("큰 목표의 이름을 적어 주세요")
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE goals SET title=?, state='active' WHERE id=? AND state IN ('draft','active')`, strings.TrimSpace(title), goal)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		rows, err := tx.QueryContext(ctx, `SELECT id, seq, done_ms > 0 OR EXISTS (SELECT 1 FROM runs WHERE runs.stage_id = stages.id) FROM stages WHERE goal_id=?`, goal)
		if err != nil {
			return err
		}
		used, seqs := map[int64]bool{}, map[int64]int{}
		for rows.Next() {
			var id int64
			var seq int
			var u bool
			if err := rows.Scan(&id, &seq, &u); err != nil {
				rows.Close()
				return err
			}
			used[id], seqs[id] = u, seq
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		keep := map[int64]bool{}
		for i, st := range stages {
			if st.ID == 0 {
				continue
			}
			if _, ok := used[st.ID]; !ok || keep[st.ID] {
				return fmt.Errorf("%d단계가 이 목표에 없습니다. 창을 다시 열어 주세요", i+1)
			}
			keep[st.ID] = true
		}
		for id, u := range used {
			if keep[id] {
				continue
			}
			if u {
				return fmt.Errorf("%d단계는 이미 시작했거나 끝나서 뺄 수 없습니다", seqs[id])
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM stages WHERE id=?`, id); err != nil {
				return err
			}
		}
		return writeStages(ctx, tx, goal, stages)
	})
}

// ArchiveGoal은 목표를 목록에서 뺀다. 실행과 기록은 그대로 남는다.
func (s *Store) ArchiveGoal(ctx context.Context, id int64) error {
	return s.one(ctx, `UPDATE goals SET state='archived' WHERE id=?`, id)
}

// SetStageDone은 단계를 완료로 표시하거나 되돌린다.
func (s *Store) SetStageDone(ctx context.Context, id int64, done bool, result string) error {
	if !done {
		return s.one(ctx, `UPDATE stages SET done_ms=0, result='' WHERE id=?`, id)
	}
	return s.one(ctx, `UPDATE stages SET done_ms=?, result=? WHERE id=?`, nowMs(), result, id)
}

// LinkRun은 실행을 단계에 연결한다.
func (s *Store) LinkRun(ctx context.Context, run, stage int64) error {
	return s.one(ctx, `UPDATE runs SET stage_id=? WHERE id=?`, stage, run)
}

func (s *Store) one(ctx context.Context, q string, args ...any) error {
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Goals는 보관하지 않은 목표를 최근 것부터 돌려준다.
func (s *Store) Goals(ctx context.Context) ([]Goal, error) {
	return s.goals(ctx, `WHERE state != 'archived' ORDER BY id DESC`)
}

// Goal은 목표 하나다.
func (s *Store) Goal(ctx context.Context, id int64) (Goal, error) {
	gs, err := s.goals(ctx, `WHERE id = ?`, id)
	if err != nil {
		return Goal{}, err
	}
	if len(gs) == 0 {
		return Goal{}, ErrNotFound
	}
	return gs[0], nil
}

func (s *Store) goals(ctx context.Context, where string, args ...any) ([]Goal, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, goal, summary, state, tokens, created_ms FROM goals `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Goal{}
	for rows.Next() {
		var g Goal
		if err := rows.Scan(&g.ID, &g.Title, &g.Goal, &g.Summary, &g.State, &g.Tokens, &g.CreatedMs); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// Stages는 목표의 단계를 순서대로 돌려준다.
func (s *Store) Stages(ctx context.Context, goal int64) ([]Stage, error) {
	return s.stages(ctx, `WHERE goal_id = ? ORDER BY seq`, goal)
}

// Stage는 단계 하나다.
func (s *Store) Stage(ctx context.Context, id int64) (Stage, error) {
	st, err := s.stages(ctx, `WHERE id = ?`, id)
	if err != nil {
		return Stage{}, err
	}
	if len(st) == 0 {
		return Stage{}, ErrNotFound
	}
	return st[0], nil
}

func (s *Store) stages(ctx context.Context, where string, args ...any) ([]Stage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, goal_id, seq, title, goal, done_when, depends_on, result, done_ms FROM stages `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Stage{}
	for rows.Next() {
		var st Stage
		var deps string
		if err := rows.Scan(&st.ID, &st.GoalID, &st.Seq, &st.Title, &st.Goal, &st.DoneWhen, &deps, &st.Result, &st.DoneMs); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(deps), &st.DependsOn); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// StageRuns는 목표의 단계에 연결된 실행들을 오래된 것부터 돌려준다.
func (s *Store) StageRuns(ctx context.Context, goal int64) ([]StageRun, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.stage_id, r.state, r.summary, r.landed_commit != '',
		(SELECT COUNT(*) FROM tasks t WHERE t.run_id = r.id),
		(SELECT COUNT(*) FROM tasks t WHERE t.run_id = r.id AND t.state = 'merged'),
		(SELECT COUNT(*) FROM tasks t WHERE t.run_id = r.id AND t.state IN ('waiting_user','blocked','conflict','failed','timed_out','send_failed','interrupted')),
		(SELECT COALESCE(SUM(COALESCE(input,0)+COALESCE(cache_write,0)+COALESCE(cache_read,0)+COALESCE(output,0)),0) FROM usage u WHERE u.run_id = r.id AND u.measured = 1)
		FROM runs r JOIN stages s ON s.id = r.stage_id WHERE s.goal_id = ? ORDER BY r.id`, goal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StageRun{}
	for rows.Next() {
		var r StageRun
		if err := rows.Scan(&r.ID, &r.StageID, &r.State, &r.Summary, &r.Landed, &r.Tasks, &r.Merged, &r.Waiting, &r.TokenSum); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
