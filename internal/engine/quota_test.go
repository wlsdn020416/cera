package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/wlsdn020416/cera/internal/store"
)

// 작업자의 --settings에만 statusLine을 넣고, 사용자의 padding과 다른 작업자 설정은 그대로 둔다.
func TestClaudeWorkerStatusLine(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	if err := os.WriteFile(filepath.Join(home, "settings.json"), []byte(`{"statusLine":{"type":"command","command":"mine","padding":3}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	e := &Engine{cfg: DefaultConfig(t.TempDir(), "/opt/cera")}
	argv, _, err := e.agentArgv(store.TaskRow{Agent: "claude", Worktree: t.TempDir(), SpecPath: "/p/1.md"}, "ko")
	if err != nil {
		t.Fatal(err)
	}
	var set struct {
		Memory *bool `json:"autoMemoryEnabled"`
		Line   struct {
			Command string `json:"command"`
			Padding int    `json:"padding"`
		} `json:"statusLine"`
	}
	if err := json.Unmarshal([]byte(argv[slices.Index(argv, "--settings")+1]), &set); err != nil {
		t.Fatal(err)
	}
	if set.Memory == nil || *set.Memory || set.Line.Padding != 3 || set.Line.Command == "" || set.Line.Command == "mine" {
		t.Fatalf("%+v", set)
	}
}

func TestWorkerDone(t *testing.T) {
	h := newHarness(t, []store.NewTask{{Title: "x", Spec: "x", Agent: "codex"}})
	var done []string
	h.e.cfg.WorkerDone = func(agent string) { done = append(done, agent) }
	run, tasks, _ := h.e.CreatePlan(h.ctx, "g")
	id := tasks[0].ID
	h.e.AcceptPlan(h.ctx, run.ID)
	h.e.StartRun(h.ctx, run.ID)
	h.step()
	if len(done) != 0 {
		t.Fatalf("끝나기 전에 불렀다: %v", done)
	}
	h.git.commits["cera/t"+fmt.Sprint(id)] = []string{"c1"}
	h.report(id, "done")
	h.report(id, "done") // 같은 보고
	if !slices.Equal(done, []string{"codex"}) {
		t.Fatalf("done = %v", done)
	}
}
