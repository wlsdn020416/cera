package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOpenMigrateEventsAndRequests(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Version(); v != len(migrations) {
		t.Fatalf("version = %d", v)
	}
	e1, err := s.AppendEvent(ctx, Event{Source: "engine", Type: "state", Key: "run:1/task:1/attempt:0", Data: json.RawMessage(`{"to":"ready"}`)})
	if err != nil {
		t.Fatal(err)
	}
	e2, _ := s.AppendEvent(ctx, Event{Source: "hc", Type: "status"})
	if e2.Seq != e1.Seq+1 {
		t.Fatalf("seq %d then %d", e1.Seq, e2.Seq)
	}
	got, err := s.EventsSince(ctx, e1.Seq-1, 10)
	if err != nil || len(got) != 2 || got[0].Key == "" || string(got[1].Data) != "{}" {
		t.Fatalf("events = %+v, %v", got, err)
	}

	// 멱등성: 같은 키는 한 번만 저장되고, 앞의 응답을 찾을 수 있다.
	if err := s.SaveRequest(ctx, "k1", "task.send", map[string]string{"delivered": "started"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveRequest(ctx, "k1", "task.send", map[string]string{"delivered": "other"}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("second save err = %v", err)
	}
	resp, ok, err := s.Request(ctx, "k1")
	if err != nil || !ok || string(resp) != `{"delivered":"started"}` {
		t.Fatalf("request = %s %v %v", resp, ok, err)
	}
	s.Close()

	// 다시 열어도 이전이 다시 돌지 않고 기록이 남아 있다.
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if last, _ := s2.LastSeq(ctx); last != e2.Seq {
		t.Fatalf("last seq = %d", last)
	}
}

func TestReportMigration(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "cera.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(migrations[0] + "PRAGMA user_version=1;"); err != nil {
		t.Fatal(err)
	}
	const insert = `INSERT INTO reports(task_id,attempt,ms,status,summary,commit_sha) VALUES(1,2,3,'done','ok',?)`
	for _, sha := range []any{nil, nil, "", "abc"} {
		if _, err := db.Exec(insert, sha); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var count, first int
	if err := s.db.QueryRow("SELECT count(*),min(id) FROM reports").Scan(&count, &first); err != nil || count != 2 || first != 1 {
		t.Fatalf("migrated %d, first %d: %v", count, first, err)
	}
	for _, sha := range []any{nil, "", "abc"} {
		if _, err := s.db.Exec(insert, sha); err == nil {
			t.Fatalf("accepted duplicate %v", sha)
		}
	}
	if _, err := s.db.Exec(insert, "def"); err != nil {
		t.Fatal(err)
	}
}

func TestDBURI(t *testing.T) {
	name := "project %23#한글"
	if runtime.GOOS != "windows" {
		name += "?foo"
	}
	dir := filepath.Join(t.TempDir(), name)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := os.Stat(filepath.Join(dir, "cera.db")); err != nil {
		t.Fatal(err)
	}
	var enabled int
	if err := s.db.QueryRow("PRAGMA foreign_keys").Scan(&enabled); err != nil || enabled != 1 {
		t.Fatalf("pragma=%d: %v", enabled, err)
	}
}

func TestUpgradePendingEngineRecords(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "cera.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, migration := range migrations[:3] {
		if _, err := db.Exec(migration); err != nil {
			t.Fatal(err)
		}
	}
	_, err = db.Exec(`PRAGMA user_version=3;
 INSERT INTO runs(id,goal,repo,state,created_ms) VALUES(1,'g','','running',10);
 INSERT INTO tasks(id,run_id,title,spec_path,agent,state,updated_ms) VALUES(1,1,'t','','codex','working',12);
 INSERT INTO reports(task_id,attempt,ms,status,summary,commit_sha) VALUES(1,0,13,'done','ready','abc');
 INSERT INTO messages(id,task_id,ms,sender,text,delivered) VALUES('msg',1,10,'engine','text','pending');`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	row, err := s.Task(t.Context(), 1)
	if err != nil || row.WorkStarted != 12 || row.SpecBody != nil {
		t.Fatal(row, err)
	}
	r, err := s.TaskReport(t.Context(), row, true)
	if err != nil || r.Commit != "abc" {
		t.Fatal(r, err)
	}
	if m, err := s.Messages(t.Context(), 1); err != nil || len(m) != 1 || m[0].Delivered != "unknown" {
		t.Fatal(m, err)
	}
}
