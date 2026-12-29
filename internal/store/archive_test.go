package store

import (
	"context"
	"errors"
	"testing"
)

// 합치지 않은 결과나 진행 중인 실행은 치우지 않고, 치운 실행은 기록이 남아 되돌릴 수 있다.
func TestArchiveRuns(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i, q := range []string{
		`'draft', ''`, `'running', ''`, `'done', ''`, `'done', 'abc'`, `'cancelled', ''`,
	} {
		if _, err := s.db.Exec(`INSERT INTO runs(id, goal, repo, created_ms, state, landed_commit) VALUES(?, 'g', '/p', 1, `+q+`)`, i+1); err != nil {
			t.Fatal(err)
		}
	}
	for i, state := range []string{"reported", "working"} { // 6: 멈춤, 7: 멈췄지만 도는 작업이 있음
		if _, err := s.db.Exec(`INSERT INTO runs(id, goal, repo, created_ms, state) VALUES(?, 'g', '/p', 1, 'paused')`, 6+i); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO tasks(run_id, title, spec_path, scope, agent, state, updated_ms) VALUES(?, 't', '', '[]', 'claude', ?, 1)`, 6+i, state); err != nil {
			t.Fatal(err)
		}
	}
	archived := func(id int64) bool {
		r, err := s.Run(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return r.ArchivedMs != 0
	}
	for _, id := range []int64{2, 3, 7} {
		if err := s.ArchiveRuns(ctx, []int64{4, id}, true); !errors.Is(err, ErrStale) || archived(4) || archived(id) {
			t.Fatalf("%d: %v", id, err)
		}
	}
	if err := s.ArchiveRuns(ctx, []int64{1, 4, 5, 6}, true); err != nil || !archived(6) || !archived(1) || !archived(4) || !archived(5) {
		t.Fatal(err)
	}
	if err := s.ArchiveRuns(ctx, []int64{4}, false); err != nil || archived(4) || !archived(1) {
		t.Fatal(err)
	}
}
