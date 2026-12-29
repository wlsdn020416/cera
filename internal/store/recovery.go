package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ValidateDependencies는 계획의 1부터 시작하는 의존 번호와 순환을 검사한다.
func ValidateDependencies(deps [][]int) error {
	if len(deps) == 0 {
		return errors.New("계획에는 작업이 하나 이상 필요합니다")
	}
	visiting, done := make([]bool, len(deps)), make([]bool, len(deps))
	var visit func(int) error
	visit = func(i int) error {
		if visiting[i] {
			return fmt.Errorf("작업 %d의 선행 관계가 순환합니다", i+1)
		}
		if done[i] {
			return nil
		}
		visiting[i] = true
		for _, d := range deps[i] {
			if d < 1 || d > len(deps) {
				return fmt.Errorf("작업 %d의 선행 작업 번호 %d가 올바르지 않습니다", i+1, d)
			}
			if err := visit(d - 1); err != nil {
				return err
			}
		}
		visiting[i] = false
		done[i] = true
		return nil
	}
	for i := range deps {
		if err := visit(i); err != nil {
			return err
		}
	}
	return nil
}

// ApplyReport는 보고와 상태 전이를 함께 기록한다. 구버전의 미반영 보고도 한 번만 반영한다.
func (s *Store) ApplyReport(ctx context.Context, r Report, c Change) (bool, error) {
	var applied bool
	err := s.tx(ctx, func(tx *sql.Tx) error {
		inserted, err := insertReport(ctx, tx, r)
		if err != nil {
			return err
		}
		if !inserted && r.Status == "blocked" {
			// 답을 받고 다시 일하다 또 막히거나 사유가 바뀐 보고는 중복이 아니다. 최신 사유로 다시 반영한다.
			if _, err := tx.ExecContext(ctx, `UPDATE reports SET applied=0, ms=?, summary=?, file=? WHERE task_id=? AND attempt=? AND status='blocked' AND applied=1
				AND EXISTS (SELECT 1 FROM tasks WHERE tasks.id=reports.task_id AND (tasks.state='working' OR tasks.state='blocked' AND reports.summary<>?))`,
				nowMs(), r.Summary, nullStr(r.File), r.TaskID, r.Attempt, r.Summary); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, `UPDATE reports SET applied=1 WHERE task_id=? AND attempt=? AND status=? AND COALESCE(commit_sha,'')=? AND applied=0`, r.TaskID, r.Attempt, r.Status, r.Commit)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		applied = true
		c.Attempt = &r.Attempt
		return changeTask(ctx, tx, r.TaskID, c)
	})
	return applied && err == nil, err
}

// TaskReport는 현재 시도의 미반영 보고 또는 최초 완료 보고를 찾는다.
// 구버전에서 상태 전이가 거절된 뒤 추가된 완료 보고는 승인 대상을 바꾸지 않는다.
func (s *Store) TaskReport(ctx context.Context, t TaskRow, pending bool) (Report, error) {
	q := `SELECT id,status,summary,COALESCE(file,''),COALESCE(commit_sha,'') FROM reports WHERE task_id=? AND attempt=?`
	if pending {
		q += ` AND applied=0 ORDER BY id DESC LIMIT 1`
	} else {
		q += ` AND status='done' ORDER BY id LIMIT 1`
	}
	r := Report{TaskID: t.ID, Attempt: t.Attempt}
	err := s.db.QueryRowContext(ctx, q, t.ID, t.Attempt).Scan(&r.ID, &r.Status, &r.Summary, &r.File, &r.Commit)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// ClaimMessage 이후 종료되면 전송 여부가 불명이므로 다시 보내지 않는다.
func (s *Store) ClaimMessage(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE messages SET delivered='sending' WHERE id=? AND sender='engine' AND delivered='pending'`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) CheckResult(ctx context.Context, key string) (path string, passed bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT output_path, exit_code=0 FROM results_cache WHERE key=?`, key).Scan(&path, &passed)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

func (s *Store) SaveCheckResult(ctx context.Context, key, path string, passed bool) error {
	code := 1
	if passed {
		code = 0
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO results_cache(key,exit_code,output_path,ms) VALUES(?,?,?,?) ON CONFLICT(key) DO UPDATE SET exit_code=excluded.exit_code,output_path=excluded.output_path,ms=excluded.ms`, key, code, path, nowMs())
	return err
}
