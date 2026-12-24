package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// SaveDraft는 남은 작업의 ID를 유지하고 순번을 다시 매긴다. removed는 빠진 작업 ID(없으면 0).
func (s *Store) SaveDraft(ctx context.Context, runID int64, tasks []TaskRow, removed int64) error {
	seq := make(map[int64]int, len(tasks))
	for i, t := range tasks {
		if t.RunID != runID || seq[t.ID] != 0 || t.ID == removed {
			return errors.New("초안의 작업 목록이 올바르지 않습니다")
		}
		seq[t.ID] = i + 1
	}
	// DB와 API의 선행 작업은 ID, 계획 검증은 1부터 시작하는 순번을 쓴다.
	deps := make([][]int, len(tasks))
	for i, t := range tasks {
		for _, id := range t.DependsOn {
			if seq[id] == 0 {
				return fmt.Errorf("초안에 해당 선행 작업이 없습니다(작업 ID %d)", id)
			}
			deps[i] = append(deps[i], seq[id])
		}
	}
	if err := ValidateDependencies(deps); err != nil {
		return err
	}

	return s.tx(ctx, func(tx *sql.Tx) error {
		var state string
		err := tx.QueryRowContext(ctx, `SELECT state FROM runs WHERE id = ?`, runID).Scan(&state)
		if err != nil {
			return err
		}
		if state != "draft" {
			return ErrStale
		}
		if removed != 0 {
			res, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE run_id = ? AND id = ? AND state = 'planned'`, runID, removed)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return ErrStale
			}
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE run_id = ?`, runID).Scan(&count); err != nil {
			return err
		}
		if count != len(tasks) {
			return ErrStale
		}
		ms := nowMs()
		for i, t := range tasks {
			scope, _ := json.Marshal(nonNil(t.Scope))
			ids, _ := json.Marshal(t.DependsOn)
			res, err := tx.ExecContext(ctx, `UPDATE tasks SET seq = ?, title = ?, spec_body = ?, scope = ?,
				depends_on = ?, agent = ?, check_cmd = ?, size = ?, updated_ms = ?
				WHERE run_id = ? AND id = ? AND state = 'planned'`,
				i+1, t.Title, t.SpecBody, string(scope), string(ids), t.Agent, t.Check, t.Size, ms, runID, t.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return ErrStale
			}
		}
		return insertEvent(tx, ctx, &runID, nil, "engine", "plan.edited", "", nil)
	})
}
