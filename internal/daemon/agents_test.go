package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/wlsdn020416/cera/internal/agents"
	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/engine"
)

func TestAgentSettingsRPC(t *testing.T) {
	d := testDaemon(t)
	c := daemonClient(t, d)
	ctx := t.Context()
	var got agents.Settings
	if err := c.Call(ctx, "agents.get", nil, &got); err != nil || got != agents.Defaults() || got.AutoSwitch {
		t.Fatalf("default: %+v %v", got, err)
	}
	next := agents.Settings{Chat: "codex", Plan: "codex", Review: "claude", Worker: "auto", AutoSwitch: true}
	if err := c.Call(ctx, "agents.set", next, nil); err != nil {
		t.Fatal(err)
	}
	bad := next
	bad.Worker = "unknown"
	if err := c.Call(ctx, "agents.set", bad, nil); !api.IsKind(err, "bad_params") {
		t.Fatal(err)
	}
	if New(d.cfg).agentSettings() != next {
		t.Fatal("saved policy changed")
	}
}

// An isolated CLI stand-in exercises the daemon, schemas and the Codex file
// transport without using a login or sending project information to a service.
func TestCodexOnlyProject(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	d := testDaemon(t)
	ctx := t.Context()
	root, err := d.openProject(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "init", root).Run(); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := `#!/bin/sh
set -eu
while [ "$#" -gt 0 ]; do
 case "$1" in
  --output-schema) shift; schema=$1 ;;
  -o) shift; out=$1 ;;
 esac
 shift
done
cat >/dev/null
case "$(cat "$schema")" in
 *'"message"'*) result='{"message":"ok","goal":"g"}';;
 *'"stages"'*) result='{"title":"t","summary":"s","stages":[{"title":"t","goal":"g","done_when":"d","depends_on":[]}]}';;
 *'"tasks"'*) result='{"summary":"s","branch":"feat/test","tasks":[{"title":"task","spec":"edit","scope":["foo"],"depends_on":[],"agent":"claude","check":"","size":"small"}]}';;
 *'"verdict"'*) result='{"verdict":"pass","summary":"ok","findings":[]}';;
 *) exit 4 ;;
esac
printf '%s' "$result" > "$out"
`
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexit 12\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	var cancel context.CancelFunc
	d.runCtx, cancel = context.WithCancel(ctx)
	t.Cleanup(func() { cancel(); d.loops.Wait() })
	c := daemonClient(t, d)
	reviewer := judgeAdapter{d.newJudge(d.projects[root])}
	settings := agents.Settings{Plan: "codex", Chat: "codex", Review: "codex", Worker: "codex"}
	if err := c.Call(ctx, "agents.set", settings, nil); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"goal.chat", "goal.design", "plan.create"} {
		params := map[string]any{"project": root, "goal": "task"}
		if method == "goal.chat" {
			params["chat"] = "chat"
			params["messages"] = []map[string]string{{"role": "user", "text": "task"}}
		}
		var run RunView
		var result any
		if method == "plan.create" {
			result = &run
		}
		if err := c.Call(ctx, method, params, result); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		if method == "plan.create" && (len(run.Tasks) != 1 || run.Tasks[0].Agent != "codex") {
			t.Fatalf("%+v", run)
		}
	}
	if _, err := reviewer.Review(ctx, 0, []engine.ReviewItem{{TaskID: 1, Report: "done"}}); err != nil {
		t.Fatal(err)
	}
}
