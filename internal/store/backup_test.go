package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackup(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	path := func(int64) string { return "" }
	if _, _, err := s.CreateRun(t.Context(), "목표", "", "/r", []NewTask{{Title: "A"}}, path); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 28, 9, 0, 0, 0, time.Local)
	for i := range 10 {
		for range 2 { // 같은 날 두 번 불러도 하나
			if err := s.Backup(t.Context(), day.AddDate(0, 0, i)); err != nil {
				t.Fatal(err)
			}
		}
	}
	files, _ := filepath.Glob(filepath.Join(s.Dir, "backups", "*"))
	if len(files) != backupKeep || filepath.Base(files[0]) != "cera-20261231.db" {
		t.Fatal(files)
	}
	// 복사본을 제자리에 두면 그대로 열린다.
	dir := t.TempDir()
	b, _ := os.ReadFile(files[0])
	if err := os.WriteFile(filepath.Join(dir, "cera.db"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if runs, err := r.Runs(t.Context()); err != nil || len(runs) != 1 || runs[0].Goal != "목표" {
		t.Fatal(runs, err)
	}
}
