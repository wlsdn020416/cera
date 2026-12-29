package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// JudgmentOutput은 실행이 달라도 같은 입력의 판단을 찾는다.
func (s *Store) JudgmentOutput(ctx context.Context, kind, hash string) (path, model string, found bool, err error) {
	err = s.db.QueryRowContext(ctx,
		"SELECT output_path, model FROM judgments WHERE kind=? AND input_hash=?", kind, hash,
	).Scan(&path, &model)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	return path, model, err == nil, err
}

// Judgment는 검사를 통과한 판단 하나와 재시도까지 합친 사용량이다.
type Judgment struct {
	RunID, DurationMS                    int64
	Kind, InputHash, Model, Verdict      string
	Chat                                 string // 목표 대화 ID(kind=chat)
	Input, CacheWrite, CacheRead, Output int64
	CostUSD                              *float64
	Measured                             bool
}

// SaveJudgment는 원문을 모두 쓴 뒤에만 판단과 사용량을 함께 공개한다.
// 모델 호출 중에는 DB 연결을 점유하지 않는다.
func (s *Store) SaveJudgment(ctx context.Context, dir string, j Judgment, input, output, raw []byte) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO judgments
		(run_id,ms,kind,input_hash,model,input_path,output_path,verdict,duration_ms,chat)
		VALUES(?,?,?,?,?,'','',NULLIF(?,''),?,?)`,
		j.RunID, nowMs(), j.Kind, j.InputHash, j.Model, j.Verdict, j.DurationMS, j.Chat)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	dir = filepath.Join(dir, strconv.FormatInt(id, 10))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	inPath, outPath := filepath.Join(dir, "input.txt"), filepath.Join(dir, "output.json")
	for path, data := range map[string][]byte{
		inPath: input, outPath: output, filepath.Join(dir, "raw.txt"): raw,
	} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE judgments SET input_path=?, output_path=? WHERE id=?", inPath, outPath, id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage
		(run_id,role,source,model,input,cache_write,cache_read,output,cost_usd,measured)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, j.RunID, "judge."+j.Kind, fmt.Sprintf("judgment:%d", id),
		j.Model, j.Input, j.CacheWrite, j.CacheRead, j.Output, j.CostUSD, j.Measured)
	if err != nil {
		return err
	}
	return tx.Commit()
}
