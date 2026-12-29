package quota

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wlsdn020416/cera/internal/meter"
	"github.com/wlsdn020416/cera/internal/update"
)

const secret = "someone@example.com"

// TestMain은 시험 실행 파일을 가짜 app-server로도 쓴다.
func TestMain(m *testing.M) {
	switch os.Getenv("QUOTA_FAKE") {
	case "":
		os.Exit(m.Run())
	case "child":
		time.Sleep(time.Minute)
	default:
		fakeServer(os.Getenv("QUOTA_FAKE"), os.Getenv("QUOTA_FAKE_DIR"))
	}
}

func fakeServer(mode, dir string) {
	note := func(name, text string) {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintln(f, text)
			f.Close()
		}
	}
	child := exec.Command(os.Args[0])
	child.Env = append(os.Environ(), "QUOTA_FAKE=child")
	child.Stdout = os.Stdout // 출력을 쥔 자식이 남아도 조회가 끝나야 한다
	if child.Start() == nil {
		note("pids", strconv.Itoa(child.Process.Pid))
	}
	note("pids", strconv.Itoa(os.Getpid()))
	note("runs", "x")
	if mode == "old" {
		fmt.Fprintln(os.Stderr, "error: unrecognized subcommand 'app-server'")
		os.Exit(2)
	}
	if mode == "crash" {
		fmt.Fprintln(os.Stderr, "boom "+secret)
		os.Exit(1)
	}
	results := map[string]string{
		"ok": `"result":{"ordinaryUsageAllowed":true,"accountId":"` + secret + `","rateLimits":{"limitId":"codex","planType":"pro",
			"primary":{"usedPercent":12,"windowDurationMins":300,"resetsAt":1800000000},"secondary":{"usedPercent":0,"windowDurationMins":10080,"resetsAt":1800100000}}}`,
		"many": `"result":{"ordinaryUsageAllowed":false,"rateLimits":{"primary":{"usedPercent":99}},"rateLimitsByLimitId":{
			"alpha":{"limitName":"Alpha","primary":{"usedPercent":5}},"broken":7,"codex":{"primary":{"usedPercent":1},"secondary":{"usedPercent":2}}}}`,
		"missing": `"result":{"rateLimits":{"primary":{"usedPercent":40,"windowDurationMins":null},"secondary":null}}`,
		"error":   `"error":{"code":-32603,"message":"backend said no to ` + secret + `"}`,
		"login":   `"error":{"code":-32600,"message":"codex account authentication required to read rate limits"}`,
		"unknown": `"error":{"code":-32600,"message":"Invalid request: unknown variant account/rateLimits/read"}`,
	}
	var steps []string
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal(in.Bytes(), &m)
		steps = append(steps, m.Method)
		switch m.Method {
		case "initialize":
			fmt.Printf("{\"id\":%s,\"result\":{}}\n{\"method\":\"account/updated\",\"params\":{}}\n", m.ID)
		case "account/rateLimits/read":
			note("steps", strings.Join(steps, " "))
			switch mode {
			case "hang":
				time.Sleep(time.Minute)
			case "garbage":
				fmt.Println("not json " + secret)
				time.Sleep(time.Minute)
			case "slow":
				time.Sleep(300 * time.Millisecond)
				mode = "ok"
			}
			// 서버가 보낸 같은 번호의 요청은 응답이 아니다.
			fmt.Printf("{\"id\":%s,\"method\":\"attestation/generate\"}\n{\"id\":%s,%s}\n", m.ID, m.ID, strings.NewReplacer("\n", "", "\t", "").Replace(results[mode]))
		}
	}
	if mode != "ok" {
		time.Sleep(time.Minute) // 입력이 닫혀도 끝나지 않는 서버
	}
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type fixture struct {
	*Service
	t     *testing.T
	dir   string // 가짜 서버의 기록
	clock *clock
	logs  *bytes.Buffer
}

func newFixture(t *testing.T, mode string, change func(*Config)) *fixture {
	t.Helper()
	f := &fixture{t: t, dir: t.TempDir(), clock: &clock{t: time.UnixMilli(1_790_000_000_000)}, logs: &bytes.Buffer{}}
	t.Setenv("QUOTA_FAKE_DIR", f.dir)
	f.mode(mode)
	cfg := Config{Dir: t.TempDir(), Command: []string{os.Args[0]}, Now: f.clock.now, Logger: log.New(f.logs, "", 0)}
	if change != nil {
		change(&cfg)
	}
	f.Service = New(cfg)
	t.Cleanup(func() {
		f.Close()
		f.wantNoProcess()
		b, _ := os.ReadFile(f.file())
		if strings.Contains(string(b)+f.logs.String(), secret) {
			t.Error("계정 정보가 파일이나 로그에 남았다")
		}
	})
	return f
}

func (f *fixture) mode(m string) { f.t.Setenv("QUOTA_FAKE", m) }

func (f *fixture) runs() int {
	b, _ := os.ReadFile(filepath.Join(f.dir, "runs"))
	return bytes.Count(b, []byte("x"))
}

func (f *fixture) refresh(force bool) Agent {
	f.t.Helper()
	list, err := f.Refresh(f.t.Context(), force)
	if err != nil {
		f.t.Fatal(err)
	}
	if len(list) != 2 || list[0].Agent != "claude" || list[1].Agent != "codex" {
		f.t.Fatalf("list = %+v", list)
	}
	if b, _ := json.Marshal(list); strings.Contains(string(b), secret) {
		f.t.Fatalf("계정 정보를 돌려줬다: %s", b)
	}
	return list[1]
}

func (f *fixture) wantNoProcess() {
	f.t.Helper()
	b, _ := os.ReadFile(filepath.Join(f.dir, "pids"))
	for _, p := range strings.Fields(string(b)) {
		pid, _ := strconv.Atoi(p)
		deadline := time.Now().Add(3 * time.Second)
		for update.ProcessAlive(pid) {
			if time.Now().After(deadline) {
				f.t.Errorf("프로세스 %d가 남았다", pid)
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func text(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestCodexReplies(t *testing.T) {
	for _, tc := range []struct{ mode, state, allowed, buckets string }{
		{"ok", StateOK, "true", `[{"id":"codex:primary","name":"","window_min":300,"used_percent":12,"resets_ms":1800000000000},{"id":"codex:secondary","name":"","window_min":10080,"used_percent":0,"resets_ms":1800100000000}]`},
		{"many", StateOK, "false", `[{"id":"codex:primary","name":"","window_min":null,"used_percent":1,"resets_ms":null},{"id":"codex:secondary","name":"","window_min":null,"used_percent":2,"resets_ms":null},{"id":"alpha:primary","name":"Alpha","window_min":null,"used_percent":5,"resets_ms":null}]`},
		{"missing", StateOK, "null", `[{"id":"codex:primary","name":"","window_min":null,"used_percent":40,"resets_ms":null}]`},
		{"error", StateError, "null", `[]`},
		{"garbage", StateError, "null", `[]`},
		{"crash", StateError, "null", `[]`},
		{"login", StateLogin, "null", `[]`},
		{"unknown", StateUnsupported, "null", `[]`},
		{"old", StateUnsupported, "null", `[]`},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f := newFixture(t, tc.mode, nil)
			a := f.refresh(true)
			if a.State != tc.state || text(a.Allowed) != tc.allowed || text(a.Buckets) != tc.buckets {
				t.Fatalf("got %s", text(a))
			}
			if (a.Error != "") != failed(tc.state) || (a.ObservedMs != 0) != (tc.state == StateOK) {
				t.Fatalf("got %s", text(a))
			}
			f.wantNoProcess()
			if b, _ := os.ReadFile(filepath.Join(f.dir, "steps")); tc.mode == "ok" && string(b) != "initialize initialized account/rateLimits/read\n" {
				t.Fatalf("steps = %s", b)
			}
		})
	}
}

func TestCodexMissing(t *testing.T) {
	f := newFixture(t, "ok", func(c *Config) { c.Command = []string{"cera-no-such-codex"} })
	if a := f.refresh(true); a.State != StateUnsupported || a.Source != "" {
		t.Fatalf("got %s", text(a))
	}
}

func TestTimeoutKeepsLastValue(t *testing.T) {
	f := newFixture(t, "ok", func(c *Config) { c.Timeout = 3 * time.Second })
	before := f.refresh(true)
	f.mode("hang")
	start := time.Now()
	a := f.refresh(true)
	if a.State != StateError || a.Error != errTimeout.text || text(a.Buckets) != text(before.Buckets) || a.ObservedMs != before.ObservedMs {
		t.Fatalf("got %s", text(a))
	}
	if d := time.Since(start); d > 6*time.Second {
		t.Fatalf("took %s", d)
	}
	f.wantNoProcess()
}

// 데몬이 꺼지면 조회 중인 프로세스도 끝나고, 실패로 남지 않는다.
func TestCloseDuringQuery(t *testing.T) {
	f := newFixture(t, "hang", nil)
	f.Auto()
	for i := 0; f.runs() == 0 && i < 500; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	start := time.Now()
	f.Close()
	if time.Since(start) > 4*time.Second || f.runs() != 1 {
		t.Fatalf("close took %s, runs %d", time.Since(start), f.runs())
	}
	f.wantNoProcess()
	if a := f.Get()[1]; a.State != StateUnknown {
		t.Fatalf("got %s", text(a))
	}
	f.Auto()
	if f.runs() != 1 {
		t.Fatal("닫은 뒤에 조회했다")
	}
}

func TestCallerCancel(t *testing.T) {
	f := newFixture(t, "slow", nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.Refresh(ctx, true); err == nil {
		t.Fatal("취소한 호출이 기다렸다")
	}
	if a := f.refresh(true); a.State != StateOK || f.runs() != 1 {
		t.Fatalf("runs %d, got %s", f.runs(), text(a))
	}
}

func TestConcurrentRefreshIsOneQuery(t *testing.T) {
	f := newFixture(t, "slow", nil)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if list, err := f.Refresh(t.Context(), i%2 == 0); err != nil || list[1].State != StateOK {
				t.Errorf("%v %v", list, err)
			}
		})
	}
	wg.Wait()
	if f.runs() != 1 {
		t.Fatalf("runs = %d", f.runs())
	}
}

func TestRefreshInterval(t *testing.T) {
	f := newFixture(t, "ok", nil)
	step := func(d time.Duration, force bool, want int) {
		t.Helper()
		f.clock.add(d)
		f.refresh(force)
		if f.runs() != want {
			t.Fatalf("runs = %d, want %d", f.runs(), want)
		}
	}
	step(0, false, 1)
	step(5*time.Minute-time.Second, false, 1)
	step(0, true, 2)
	step(5*time.Minute, false, 3)
	// 연속 실패: 5, 10, 20, 40분, 그 뒤로는 1시간.
	f.mode("old")
	n := 3
	for _, wait := range []time.Duration{5, 5, 10, 20, 40, 60, 60} {
		step(wait*time.Minute-time.Second, false, n)
		n++
		step(time.Second, false, n)
	}
	// 성공하면 다시 5분.
	f.mode("ok")
	step(0, true, n+1)
	step(5*time.Minute, false, n+2)
}

func TestLogFallback(t *testing.T) {
	var lim *meter.Limits
	f := newFixture(t, "ok", func(c *Config) { c.Log = func() *meter.Limits { return lim } })
	lim = &meter.Limits{PrimaryPercent: 70, SeenMs: f.clock.now().Add(time.Minute).UnixMilli()}
	if a := f.refresh(true); a.Source != SourceAppServer {
		t.Fatalf("성공했는데 기록 값을 썼다: %s", text(a))
	}
	f.clock.add(2 * time.Minute)
	f.mode("old")
	a := f.refresh(true)
	want := `[{"id":"codex:primary","name":"","window_min":null,"used_percent":70,"resets_ms":null}]`
	if a.State != StateUnsupported || a.Source != SourceLog || a.ObservedMs != lim.SeenMs || a.Allowed != nil || text(a.Buckets) != want {
		t.Fatalf("got %s", text(a))
	}
	// 실패한 동안에는 새 기록을 따라가고, 다시 켜도 보인다.
	lim = &meter.Limits{PrimaryPercent: 71, PrimaryWindowMin: 300, WeeklyPercent: 9, WeeklyResets: 1800000000, SeenMs: lim.SeenMs + 1}
	if a := f.Get()[1]; len(a.Buckets) != 2 || *a.Buckets[0].UsedPercent != 71 || *a.Buckets[1].ResetsMs != 1800000000000 {
		t.Fatalf("got %s", text(a))
	}
	// 빈 기록은 지난 값을 지우지 않고, 없는 첫 한도를 0%로 만들지 않는다.
	kept := lim
	lim = &meter.Limits{SeenMs: kept.SeenMs + 1}
	if a := f.Get()[1]; len(a.Buckets) != 2 || a.ObservedMs != kept.SeenMs {
		t.Fatalf("got %s", text(a))
	}
	if b := logBuckets(&meter.Limits{WeeklyPercent: 9}); len(b) != 1 || b[0].ID != "codex:secondary" {
		t.Fatalf("got %s", text(b))
	}
	if b := logBuckets(&meter.Limits{PrimaryWindowMin: 300}); len(b) != 1 || *b[0].UsedPercent != 0 {
		t.Fatalf("got %s", text(b))
	}
	again := New(Config{Dir: f.cfg.Dir, Now: f.clock.now})
	defer again.Close()
	if got := again.Get()[1]; got.Source != SourceLog || len(got.Buckets) != 2 {
		t.Fatalf("got %s", text(got))
	}
}

func TestSaveAndStale(t *testing.T) {
	f := newFixture(t, "many", nil)
	f.refresh(true)
	f.SetClaude(ParseStatusLine([]byte(`{"rate_limits":{"five_hour":{"used_percentage":1.5,"resets_at":1700000000}}}`)))
	f.SetClaude(nil) // 값이 없는 소식은 지난 값을 지우지 않는다
	reopen := func() []Agent {
		s := New(Config{Dir: f.cfg.Dir, Now: f.clock.now, Command: []string{"cera-no-such-codex"}})
		defer s.Close()
		return s.Get()
	}
	if got := reopen(); text(got) != text(f.Get()) || got[0].State != StateOK || got[1].State != StateOK {
		t.Fatalf("got %s", text(got))
	}
	f.clock.add(15 * time.Minute)
	if got := reopen(); got[0].State != StateOK || got[1].State != StateOK {
		t.Fatalf("got %s", text(got))
	}
	f.clock.add(time.Second)
	// 초기화 시각이 지났어도 값과 허용 여부를 바꾸지 않는다.
	got := reopen()
	if got[0].State != StateStale || *got[0].Buckets[0].UsedPercent != 1.5 || got[1].State != StateStale || got[1].Allowed == nil || *got[1].Allowed {
		t.Fatalf("got %s", text(got))
	}
	for _, broken := range []string{"{", "null", `{"claude":[]}`, `{"claude":{"agent":"codex"},"codex":{"agent":"claude"}}`} {
		if err := os.WriteFile(f.file(), []byte(broken), 0o600); err != nil {
			t.Fatal(err)
		}
		want := `[{"agent":"claude","state":"unknown","source":"","observed_ms":0,"allowed":null,"error":"","buckets":[]},{"agent":"codex","state":"unknown","source":"","observed_ms":0,"allowed":null,"error":"","buckets":[]}]`
		if got := text(reopen()); got != want {
			t.Fatalf("%s: got %s", broken, got)
		}
	}
}
