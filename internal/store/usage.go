package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// UsageRow는 usage 표의 한 줄이다. Source가 같으면 덮어쓴다(측정은 누적값을 다시 읽는다).
type UsageRow struct {
	RunID, TaskID                        int64
	Role, Source, Model                  string
	Input, CacheWrite, CacheRead, Output int64
	Measured                             bool
}

// UpsertUsage는 측정값을 저장하고, 값이 바뀌었으면 true를 돌려준다.
func (s *Store) UpsertUsage(ctx context.Context, u UsageRow) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO usage
		(run_id,task_id,role,source,model,input,cache_write,cache_read,output,measured)
		VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(source) DO UPDATE SET model=excluded.model, input=excluded.input,
		 cache_write=excluded.cache_write, cache_read=excluded.cache_read, output=excluded.output, measured=excluded.measured
		WHERE usage.input IS NOT excluded.input OR usage.cache_write IS NOT excluded.cache_write
		 OR usage.cache_read IS NOT excluded.cache_read OR usage.output IS NOT excluded.output
		 OR usage.model IS NOT excluded.model`,
		u.RunID, nullInt(u.TaskID), u.Role, u.Source, u.Model, u.Input, u.CacheWrite, u.CacheRead, u.Output, u.Measured)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func nullInt(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

// Tokens는 역할 묶음 하나의 합이다.
type Tokens struct {
	Input      int64 `json:"input"`
	CacheWrite int64 `json:"cache_write"`
	CacheRead  int64 `json:"cache_read"`
	Output     int64 `json:"output"`
	Total      int64 `json:"total"`
	Calls      int64 `json:"calls"` // 합친 줄 수(판단 호출 수, 작업자 세션 수)
}

// Cost는 실행(또는 프로젝트 전체) 사용량 요약이다.
// Wax(밀랍) = 판단 호출(계획·리뷰 등 role judge.*), Honey(꿀) = 작업자(role worker).
type Cost struct {
	RunID  int64             `json:"run_id,omitempty"`
	Wax    Tokens            `json:"wax"`
	Honey  Tokens            `json:"honey"`
	ByTask map[int64]Tokens  `json:"by_task"`
	ByRole map[string]Tokens `json:"by_role"`
}

// CostOf는 runID의 사용량을 합친다. runID가 0이면 프로젝트 전체.
func (s *Store) CostOf(ctx context.Context, runID int64) (Cost, error) {
	q := `SELECT role, COALESCE(task_id,0), COALESCE(SUM(input),0), COALESCE(SUM(cache_write),0),
		COALESCE(SUM(cache_read),0), COALESCE(SUM(output),0), COUNT(*)
		FROM usage WHERE measured=1`
	var args []any
	if runID != 0 {
		q += " AND run_id=?"
		args = append(args, runID)
	}
	q += " GROUP BY role, COALESCE(task_id,0)"
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return Cost{}, err
	}
	defer rows.Close()
	c := Cost{RunID: runID, ByTask: map[int64]Tokens{}, ByRole: map[string]Tokens{}}
	for rows.Next() {
		var role string
		var task int64
		var t Tokens
		if err := rows.Scan(&role, &task, &t.Input, &t.CacheWrite, &t.CacheRead, &t.Output, &t.Calls); err != nil {
			return Cost{}, err
		}
		t.Total = t.Input + t.CacheWrite + t.CacheRead + t.Output
		c.ByRole[role] = addTokens(c.ByRole[role], t)
		if role == "worker" {
			c.Honey = addTokens(c.Honey, t)
			if task != 0 {
				c.ByTask[task] = addTokens(c.ByTask[task], t)
			}
		} else {
			c.Wax = addTokens(c.Wax, t)
		}
	}
	return c, rows.Err()
}

func addTokens(a, b Tokens) Tokens {
	return Tokens{a.Input + b.Input, a.CacheWrite + b.CacheWrite, a.CacheRead + b.CacheRead, a.Output + b.Output, a.Total + b.Total, a.Calls + b.Calls}
}

// ClaimPlanJudgment는 실행을 만들기 전에 부른 계획 판단(run 없음)을 그 실행에 붙인다.
// sinceMs 이후의 run 없는 plan 판단 중 가장 최근 것 하나만 붙인다.
func (s *Store) ClaimPlanJudgment(ctx context.Context, runID, sinceMs int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM judgments
			WHERE kind='plan' AND (run_id IS NULL OR run_id=0) AND ms>=? ORDER BY id DESC LIMIT 1`, sinceMs).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE judgments SET run_id=? WHERE id=?`, runID, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE usage SET run_id=? WHERE source=? AND (run_id IS NULL OR run_id=0)`, runID, fmt.Sprintf("judgment:%d", id))
		return err
	})
}

// ClaimChat은 목표를 다듬은 대화의 사용량을 그 대화로 만든 실행에 붙인다. 이미 다른 실행에 붙은 것은 두고 간다.
func (s *Store) ClaimChat(ctx context.Context, runID int64, chat string) error {
	if chat == "" {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE usage SET run_id=? WHERE (run_id IS NULL OR run_id=0) AND source IN
			(SELECT 'judgment:'||id FROM judgments WHERE kind='chat' AND chat=?)`, runID, chat); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE judgments SET run_id=? WHERE kind='chat' AND chat=? AND (run_id IS NULL OR run_id=0)`, runID, chat)
		return err
	})
}
