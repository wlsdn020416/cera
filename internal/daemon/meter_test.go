package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wlsdn020416/cera/internal/store"
)

func TestMeasureProjectReadsWorkerLogs(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	run, tasks, err := st.CreateRun(ctx, "g", "", "r", []store.NewTask{
		{Title: "a", Agent: "claude"}, {Title: "b", Agent: "codex"},
	}, func(id int64) string { return "spec.md" })
	if err != nil {
		t.Fatal(err)
	}
	runID := run.ID
	if err := st.SetRun(ctx, runID, []string{"draft"}, "running", nil, nil); err != nil {
		t.Fatal(err)
	}
	sid := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	wt := filepath.Join(t.TempDir(), "t2")
	set := func(id int64, kv map[string]any) {
		if _, err := st.UpdateTask(ctx, id, store.Change{Set: kv}); err != nil {
			t.Fatal(err)
		}
	}
	set(tasks[0].ID, map[string]any{"session_id": sid, "worktree": "x"})
	set(tasks[1].ID, map[string]any{"worktree": wt})

	claude, codex := t.TempDir(), t.TempDir()
	mk := func(p, body string) {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
	}
	mk(filepath.Join(claude, "projects", "C--x", sid+".jsonl"),
		`{"type":"assistant","message":{"id":"m","model":"claude-sonnet-5-6","usage":{"input_tokens":1,"cache_creation_input_tokens":2,"cache_read_input_tokens":3,"output_tokens":4}}}`+"\n")
	now := time.Now()
	day := filepath.Join(codex, "sessions", now.Format("2006"), now.Format("01"), now.Format("02"))
	ts := now.UTC().Format(time.RFC3339)
	wtJSON := `"` + filepath.ToSlash(wt) + `"`
	if os.PathSeparator == '\\' {
		wtJSON = `"` + escape(wt) + `"`
	}
	mk(filepath.Join(day, "rollout-x.jsonl"),
		`{"type":"session_meta","payload":{"id":"s1","timestamp":"`+ts+`","cwd":`+wtJSON+`}}`+"\n"+
			`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":100,"cached_input_tokens":60,"output_tokens":10}}}}`+"\n")

	changed, err := measureProject(ctx, st, claude, codex, now)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	c, _ := st.CostOf(ctx, runID)
	if c.ByTask[tasks[0].ID].Total != 10 || c.ByTask[tasks[1].ID].Total != 110 || c.Honey.Calls != 2 {
		t.Fatalf("cost = %+v", c)
	}
	if changed, _ := measureProject(ctx, st, claude, codex, now); changed {
		t.Fatal("second pass without new data must not report change")
	}
}

func escape(s string) string {
	out := ""
	for _, r := range s {
		if r == '\\' {
			out += `\\`
		} else {
			out += string(r)
		}
	}
	return out
}
