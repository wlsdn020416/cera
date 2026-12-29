package judge

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/wlsdn020416/cera/internal/agents"
)

func TestProviderRoutingAndLimit(t *testing.T) {
	settings := agents.Defaults()
	var calls []string
	failCodex := false
	runner := fakeRunner(func(ctx context.Context, dir, name string, args []string, stdin []byte) ([]byte, []byte, error) {
		calls = append(calls, name)
		if name == "claude" {
			return []byte(`{"is_error":true,"result":"You've hit your limit"}`), nil, nil
		}
		if failCodex {
			return nil, []byte("usage_limit_reached"), errors.New("exit 1")
		}
		if slices.Contains(args, "sonnet") {
			t.Fatal("Claude model leaked")
		}
		return nil, nil, os.WriteFile(flagValue(t, args, "-o"), []byte(planJSON), 0600)
	})
	j := New(Config{AgentSettings: func() agents.Settings { return settings }, Runner: runner}, testStore(t))
	plan := func(goal string) error { _, _, err := j.Plan(t.Context(), 0, PlanInput{Goal: goal}); return err }
	if err := plan("one"); !errors.Is(err, agents.ErrLimit) || len(calls) != 1 {
		t.Fatalf("%v %v", err, calls)
	}
	settings.AutoSwitch = true
	if err := plan("two"); err != nil || !slices.Equal(calls, []string{"claude", "claude", "codex"}) {
		t.Fatalf("%v %v", err, calls)
	}
	settings.Plan = "codex"
	failCodex = true
	calls = nil
	if err := plan("three"); !errors.Is(err, agents.ErrLimit) || !slices.Equal(calls, []string{"codex", "claude"}) {
		t.Fatalf("%v %v", err, calls)
	}
}
