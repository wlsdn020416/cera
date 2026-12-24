package judge

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wlsdn020416/cera/internal/store"
)

const planJSON = `{"summary":"문서","tasks":[{"title":"사용법","spec":"명령 예시 추가","scope":["README.md"],"depends_on":[],"agent":"codex","check":"go test ./...","size":"small"}]}`
const reviewJSON = `{"verdict":"concerns","summary":"경계 검사 누락","findings":[{"task_id":7,"file":"main.go","line":9,"severity":"high","reason":"빈 입력에서 첫 원소 접근 시 패닉"}]}`

type fakeRunner func(ctx context.Context, dir, name string, args []string, stdin []byte) ([]byte, []byte, error)

func (f fakeRunner) Run(ctx context.Context, dir, name string, args []string, stdin []byte) ([]byte, []byte, error) {
	return f(ctx, dir, name, args, stdin)
}

func testStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func flagValue(t *testing.T, args []string, flag string) string {
	t.Helper()
	i := slices.Index(args, flag)
	if i < 0 || i+1 >= len(args) {
		t.Fatalf("missing %s in %q", flag, args)
	}
	return args[i+1]
}

// 캐시 적중과 재시도에서도 사용량은 최초 실행에 한 줄만 귀속된다.
func checkRecord(t *testing.T, s *store.Store, runID int64, kind, verdict string, want Usage) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(s.Dir, "cera.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	var got Usage
	err = db.QueryRow(`SELECT count(*),u.model,u.input,u.cache_write,u.cache_read,u.output,u.cost_usd,u.measured
		FROM judgments j JOIN usage u ON u.source='judgment:'||j.id
		WHERE j.run_id=? AND j.kind=? AND COALESCE(j.verdict,'')=? AND length(j.input_hash)=64
		AND u.run_id=j.run_id AND u.role='judge.'||j.kind AND u.model=j.model
		AND (SELECT count(*) FROM usage)=1 AND (SELECT count(*) FROM judgments)=1`,
		runID, kind, verdict).Scan(&count, &got.Model, &got.Input, &got.CacheWrite, &got.CacheRead, &got.Output, &got.CostUSD, &got.Measured)
	if err != nil || count != 1 || !reflect.DeepEqual(got, want) {
		t.Fatalf("stored usage = %+v (count=%d), want %+v: %v", got, count, want, err)
	}
}

func TestClaudePlanAndCache(t *testing.T) {
	s := testStore(t)
	dir := filepath.Join(s.Dir, "판단 기록")
	in := PlanInput{Goal: "README에 한 줄 추가", RepoSummary: "README.md", Rules: "한국어"}
	input, _ := json.Marshal(in)
	raw := `{"structured_output":` + planJSON + `,"result":"ignored","usage":{"input_tokens":10,"cache_creation_input_tokens":2,"cache_read_input_tokens":8,"output_tokens":5},"total_cost_usd":0.012,"modelUsage":{"claude-sonnet-test":{"inputTokens":10}}}`
	calls := 0
	runner := fakeRunner(func(_ context.Context, cwd, name string, args []string, stdin []byte) ([]byte, []byte, error) {
		calls++
		schema := flagValue(t, args, "--json-schema")
		want := []string{"-p", "--output-format", "json", "--no-session-persistence", "--tools", "", "--strict-mcp-config", "--disable-slash-commands", "--setting-sources", "", "--system-prompt", planPrompt, "--json-schema", schema, "--model", "sonnet", "--max-budget-usd", "0.5"}
		if name != "claude" || cwd != dir || !slices.Equal(args, want) || !bytes.Equal(stdin, input) || !json.Valid([]byte(schema)) || !strings.Contains(schema, `"depends_on"`) {
			t.Fatalf("unexpected command %s %q stdin=%s", name, args, stdin)
		}
		return []byte(raw), nil, nil
	})
	cfg := Config{Dir: dir, Runner: runner, MaxBudgetUSD: 0.5}
	p, u, err := New(cfg, s).Plan(t.Context(), 12, in)
	if err != nil || len(p.Tasks) != 1 || p.Tasks[0].Title != "사용법" || u.Model != "claude-sonnet-test" || !u.Measured || u.Input != 10 || u.CacheWrite != 2 || u.CacheRead != 8 || u.Output != 5 || u.CostUSD == nil || *u.CostUSD != 0.012 {
		t.Fatalf("plan=%+v usage=%+v err=%v", p, u, err)
	}
	for name, want := range map[string]string{"input.txt": string(input), "output.json": planJSON, "raw.txt": raw} {
		if got := readFile(t, filepath.Join(dir, "1", name)); got != want {
			t.Errorf("%s = %s", name, got)
		}
	}
	again, cached, err := New(cfg, s).Plan(t.Context(), 13, in)
	if err != nil || calls != 1 || !reflect.DeepEqual(again, p) || cached != (Usage{Model: u.Model}) {
		t.Fatalf("cached=%+v usage=%+v calls=%d err=%v", again, cached, calls, err)
	}
	checkRecord(t, s, 12, "plan", "", u)
}

func TestCacheSeparatesModelAndInput(t *testing.T) {
	s := testStore(t)
	calls := 0
	runner := fakeRunner(func(_ context.Context, _, _ string, args []string, _ []byte) ([]byte, []byte, error) {
		calls++
		model := flagValue(t, args, "--model")
		return fmt.Appendf(nil, `{"structured_output":%s,"modelUsage":{%q:{"inputTokens":3,"outputTokens":2,"costUSD":0.01}}}`, planJSON, model), nil, nil
	})
	for _, tc := range []struct{ model, goal string }{
		{"sonnet", "문서"}, {"haiku", "문서"}, {"haiku", "시험"},
	} {
		j := New(Config{Runner: runner, Model: tc.model}, s)
		_, u, err := j.Plan(t.Context(), 1, PlanInput{Goal: tc.goal})
		if err != nil || !u.Measured || u.Model != tc.model || u.Input != 3 || u.Output != 2 || u.CostUSD == nil || *u.CostUSD != 0.01 {
			t.Fatalf("usage=%+v err=%v", u, err)
		}
	}
	if calls != 3 {
		t.Fatalf("calls=%d", calls)
	}
}

func TestCodexReview(t *testing.T) {
	s := testStore(t)
	items := []ReviewItem{{TaskID: 7, Diff: "+return x[0]", Report: "완료"}, {TaskID: 8, Title: "두 번째 작업"}}
	input, _ := json.Marshal(items)
	raw := `{"type":"token_count","info":{"total_token_usage":{"input_tokens":5}}}` + "\r\n" +
		`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":100,"cached_input_tokens":71,"output_tokens":18}}}}` + "\r\n" +
		`{"type":"turn.completed"}`
	runner := fakeRunner(func(_ context.Context, _, name string, args []string, stdin []byte) ([]byte, []byte, error) {
		schemaPath := flagValue(t, args, "--output-schema")
		output := flagValue(t, args, "-o")
		want := []string{"exec", "--json", "--ephemeral", "--skip-git-repo-check", "-s", "read-only", "--output-schema", schemaPath, "-o", output, "-"}
		if name != "codex" || !slices.Equal(args, want) || string(stdin) != reviewPrompt+"\n\n"+string(input) || !strings.Contains(readFile(t, schemaPath), `"severity"`) {
			t.Fatalf("unexpected command %s %q stdin=%s", name, args, stdin)
		}
		return []byte(raw), nil, os.WriteFile(output, []byte(reviewJSON+"\r\n"), 0o600)
	})
	r, u, err := New(Config{Agent: "codex", Runner: runner}, s).Review(t.Context(), 20, items)
	if err != nil || r.Verdict != "concerns" || len(r.Findings) != 1 || r.Findings[0].TaskID != 7 || r.Findings[0].Line != 9 || !u.Measured || u.Input != 29 || u.CacheRead != 71 || u.CacheWrite != 0 || u.Output != 18 || u.CostUSD != nil {
		t.Fatalf("review=%+v usage=%+v err=%v", r, u, err)
	}
	checkRecord(t, s, 20, "review", "concerns", u)
}

func TestRetryResult(t *testing.T) {
	s := testStore(t)
	calls := 0
	runner := fakeRunner(func(_ context.Context, _, _ string, args []string, _ []byte) ([]byte, []byte, error) {
		calls++
		if slices.Contains(args, "--max-budget-usd") {
			t.Fatal("unexpected budget")
		}
		result := planJSON
		if calls == 1 {
			result = strings.Replace(result, "codex", "unknown", 1)
		}
		return fmt.Appendf(nil, `{"result":%q,"usage":{"input_tokens":12,"output_tokens":8},"total_cost_usd":0.1}`, result), nil, nil
	})
	p, u, err := New(Config{Runner: runner}, s).Plan(t.Context(), 3, PlanInput{})
	if err != nil || calls != 2 || len(p.Tasks) != 1 || p.Tasks[0].Agent != "codex" || !u.Measured || u.Input != 24 || u.Output != 16 || u.CostUSD == nil || *u.CostUSD != 0.2 {
		t.Fatalf("plan=%+v usage=%+v calls=%d err=%v", p, u, calls, err)
	}
	checkRecord(t, s, 3, "plan", "", u)
}

func TestInvalidOutput(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		calls     int
	}{
		{"missing", `{"structured_output":{"summary":"ok"}}`, 2},
		{"null", `{"structured_output":{"summary":"ok","tasks":null}}`, 2},
		{"bad array element", `{"structured_output":` + strings.Replace(planJSON, `["README.md"]`, `[1]`, 1) + `}`, 2},
		{"malformed", `{"result":"not JSON"}`, 2},
		{"is_error", `{"is_error":true,"result":"denied","structured_output":` + planJSON + `}`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			runner := fakeRunner(func(context.Context, string, string, []string, []byte) ([]byte, []byte, error) {
				calls++
				return []byte(tc.raw), nil, nil
			})
			j := New(Config{Runner: runner}, testStore(t))
			_, _, err := j.Plan(t.Context(), 1, PlanInput{})
			if err == nil || calls != tc.calls || errors.Is(err, ErrBadOutput) != (tc.calls == 2) {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestConcurrentPlan(t *testing.T) {
	s := testStore(t)
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	runner := fakeRunner(func(ctx context.Context, _, _ string, _ []string, _ []byte) ([]byte, []byte, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			return []byte(`{"structured_output":` + planJSON + `,"usage":{"input_tokens":1}}`), nil, nil
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	results := make(chan Usage, 2)
	run := func() {
		p, u, err := New(Config{Runner: runner}, s).Plan(ctx, 1, PlanInput{})
		if err != nil || len(p.Tasks) != 1 {
			t.Errorf("plan=%+v err=%v", p, err)
		}
		results <- u
	}
	go run()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	waitCtx, stopWaiting := context.WithCancel(ctx)
	stopWaiting()
	if _, _, err := New(Config{Runner: runner}, s).Plan(waitCtx, 1, PlanInput{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled waiter: %v", err)
	}
	go run()
	close(release)
	a, b := <-results, <-results
	if calls.Load() != 1 || a.Measured == b.Measured || a.Input+b.Input != 1 {
		t.Fatalf("calls=%d usages=%+v %+v", calls.Load(), a, b)
	}
}

func TestSaveFailureRollsBack(t *testing.T) {
	s := testStore(t)
	dir := filepath.Join(s.Dir, "judgments")
	// 첫 판단 폴더 자리를 파일로 막아 INSERT 이후 원문 저장을 실패시킨다.
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	block := filepath.Join(dir, "1")
	if err := os.WriteFile(block, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	runner := fakeRunner(func(context.Context, string, string, []string, []byte) ([]byte, []byte, error) {
		return []byte(`{"structured_output":` + planJSON + `}`), nil, nil
	})
	j := New(Config{Runner: runner}, s)
	if _, _, err := j.Plan(t.Context(), 1, PlanInput{}); err == nil {
		t.Fatal("expected write failure")
	}
	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	_, u, err := j.Plan(t.Context(), 2, PlanInput{})
	if err != nil || u.Measured || u.CostUSD != nil {
		t.Fatalf("usage=%+v err=%v", u, err)
	}
	checkRecord(t, s, 2, "plan", "", u)
}

func TestIntegrationHaikuPlan(t *testing.T) {
	if os.Getenv("CERA_JUDGE_IT") != "1" {
		t.Skip("set CERA_JUDGE_IT=1 to run Claude")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	j := New(Config{Model: "haiku"}, testStore(t))
	p, u, err := j.Plan(ctx, 1, PlanInput{Goal: "README에 한 줄 추가"})
	if err != nil || len(p.Tasks) != 1 || !u.Measured {
		t.Fatalf("plan=%+v usage=%+v err=%v", p, u, err)
	}
}

func TestSemanticRetry(t *testing.T) {
	var p Plan
	if err := json.Unmarshal([]byte(planJSON), &p); err != nil {
		t.Fatal(err)
	}
	p.Tasks = append(p.Tasks, p.Tasks[0])
	p.Tasks[0].DependsOn = []int{2}
	p.Tasks[1].DependsOn = []int{1}
	cycle, _ := json.Marshal(p)
	for _, tc := range []struct{ bad, good string }{
		{string(cycle), planJSON},
		{strings.Replace(planJSON, `"depends_on":[]`, `"depends_on":[2]`, 1), planJSON},
		{`{"verdict":"concerns","summary":"x","findings":[]}`, reviewJSON},
		{strings.Replace(reviewJSON, "concerns", "pass", 1), reviewJSON},
		{strings.Replace(reviewJSON, `"task_id":7`, `"task_id":9`, 1), reviewJSON},
	} {
		calls := 0
		j := New(Config{Runner: fakeRunner(func(context.Context, string, string, []string, []byte) ([]byte, []byte, error) {
			calls++
			output := tc.bad
			if calls == 2 {
				output = tc.good
			}
			return []byte(`{"structured_output":` + output + "}"), nil, nil
		})}, testStore(t))
		var err error
		if tc.good == planJSON {
			_, _, err = j.Plan(t.Context(), 1, PlanInput{})
		} else {
			_, _, err = j.Review(t.Context(), 1, []ReviewItem{{TaskID: 7}})
		}
		if err != nil || calls != 2 {
			t.Fatalf("%s: %v, calls=%d", tc.bad, err, calls)
		}
	}
}
func TestTurnCompletedUsage(t *testing.T) {
	raw := `{"type":"turn.completed","usage":{"input_tokens":15,"cached_input_tokens":10,"output_tokens":4}}`
	if u := codexUsage([]byte(raw), "m"); !u.Measured || u.Input != 5 || u.CacheRead != 10 || u.Output != 4 {
		t.Fatal(u)
	}
	both := `{"type":"token_count","total_token_usage":{"input_tokens":42}}` + "\n" + raw
	if u := codexUsage([]byte(both), "m"); u.Input != 42 || u.Output != 0 {
		t.Fatal(u)
	}
}
