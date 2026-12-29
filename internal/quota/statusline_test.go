package quota

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const statusInput = `{"session_id":"` + secret + `","cwd":"/private/project","cost":{"total_api_duration_ms":10},
"rate_limits":{"seven_day":{"used_percentage":41.2,"resets_at":1738857600,"note":"` + secret + `"},
"five_hour":{"used_percentage":0},"seven_day_opus":{"resets_at":1738857600},"new_window":{"used_percentage":3},
"spend_limit":{"used_usd":314,"limit_usd":500},"Bad Name":{"used_percentage":1},"odd":"text","worse":{"used_percentage":"x"}}}`

type lineTest struct {
	home, root, worktree string
	run                  StatusLineRun
	out                  bytes.Buffer
	clock                *clock
	sent                 [][]Usage
	err                  error
}

func newLineTest(t *testing.T) *lineTest {
	l := &lineTest{home: t.TempDir(), root: t.TempDir(), worktree: t.TempDir(), clock: &clock{t: time.Now()}}
	l.run = StatusLineRun{ClaudeHome: l.home, Dir: filepath.Join(t.TempDir(), "statusline"), Out: &l.out, Err: &l.out, Now: l.clock.now,
		Send: func(_ context.Context, u []Usage) error { l.sent = append(l.sent, u); return l.err }}
	return l
}

func (l *lineTest) do(t *testing.T, input string) (string, int) {
	t.Helper()
	l.out.Reset()
	l.run.Args = []string{"--root=" + encodePath(l.root), "--worktree=" + encodePath(l.worktree)}
	l.run.In = strings.NewReader(input)
	code := l.run.Run(t.Context())
	return l.out.String(), code
}

func settings(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func needShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
}

func TestParseStatusLine(t *testing.T) {
	got := ParseStatusLine([]byte(statusInput))
	want := `[{"id":"five_hour","used_percent":0,"resets_ms":null},{"id":"new_window","used_percent":3,"resets_ms":null},` +
		`{"id":"seven_day","used_percent":41.2,"resets_ms":1738857600000},{"id":"seven_day_opus","used_percent":null,"resets_ms":1738857600000}]`
	if text(got) != want {
		t.Fatalf("got %s", text(got))
	}
	s := New(Config{Dir: t.TempDir()})
	defer s.Close()
	s.SetClaude(got)
	a := s.Get()[0]
	if a.Source != SourceStatusLine || a.Allowed != nil || text(a.Buckets[3]) != `{"id":"seven_day_opus","name":"opus","window_min":10080,"used_percent":null,"resets_ms":1738857600000}` || a.Buckets[1].WindowMin != nil || a.Buckets[1].Name != "new_window" {
		t.Fatalf("got %s", text(a))
	}
	for _, in := range []string{"", "{", `{}`, `{"rate_limits":null}`, `{"rate_limits":[1]}`} {
		if got := ParseStatusLine([]byte(in)); len(got) != 0 {
			t.Fatalf("%q: %s", in, text(got))
		}
	}
}

func TestStatusLineKeepsUserSettings(t *testing.T) {
	l := newLineTest(t)
	if StatusLine("", l.home, l.root, l.worktree) != nil {
		t.Fatal("cera 경로가 없는데 statusLine을 넣었다")
	}
	line := StatusLine("/opt/ce ra/cera", l.home, l.root, l.worktree)
	if len(line) != 2 || line["type"] != "command" || !strings.Contains(line["command"].(string), " statusline --root=") {
		t.Fatalf("line = %v", line)
	}
	user := `{"statusLine":{"type":"command","command":"secret-command","padding":2,"refreshInterval":5}}`
	settings(t, filepath.Join(l.home, "settings.json"), user)
	line = StatusLine("/opt/cera", l.home, l.root, l.worktree)
	if line["padding"] != 2.0 || line["refreshInterval"] != 5.0 || strings.Contains(text(line), "secret-command") {
		t.Fatalf("line = %v", line)
	}
	settings(t, filepath.Join(l.root, ".claude", "settings.local.json"), `{"statusLine":{"type":"command","command":"x","padding":7}}`)
	if line = StatusLine("/opt/cera", l.home, l.root, l.worktree); line["padding"] != 7.0 {
		t.Fatalf("line = %v", line)
	}
	if b, _ := os.ReadFile(filepath.Join(l.home, "settings.json")); string(b) != user {
		t.Fatal("사용자 설정 파일을 바꿨다")
	}
}

func TestShellExe(t *testing.T) {
	for _, tc := range [][3]string{
		{"/a b/it's/cera", "darwin", `'/a b/it'\''s/cera'`},
		{`C:\Apps\cera.exe`, "windows", "C:/Apps/cera.exe"},
		{`C:\Users\A B\cera.exe`, "windows", "cera"},
	} {
		if got := shellExe(tc[0], tc[1]); got != tc[2] {
			t.Errorf("%s: %s", tc[0], got)
		}
	}
}

func TestStatusLineRunsOriginal(t *testing.T) {
	needShell(t)
	l := newLineTest(t)
	// 원래 것이 없으면 아무것도 출력하지 않지만 값은 보낸다.
	if out, code := l.do(t, statusInput); out != "" || code != 0 || len(l.sent) != 1 {
		t.Fatalf("%q %d %d", out, code, len(l.sent))
	}
	settings(t, filepath.Join(l.home, "settings.json"), `{"statusLine":{"type":"command","command":"cat; printf '\\033[32mline\\n'"}}`)
	if out, code := l.do(t, statusInput); out != statusInput+"\x1b[32mline\n" || code != 0 {
		t.Fatalf("%q %d", out, code)
	}
	// 원래 명령이 실패해도 출력과 종료 코드를 그대로 돌려준다. 입력을 읽지 않아도 된다.
	settings(t, filepath.Join(l.home, "settings.json"), `{"statusLine":{"type":"command","command":"echo part; exit 3"}}`)
	l.clock.add(time.Minute)
	l.err = errors.New("no daemon")
	if out, code := l.do(t, strings.Replace(statusInput, ":10}", ":11}", 1)); out != "part\n" || code != 3 || len(l.sent) != 2 {
		t.Fatalf("%q %d %d", out, code, len(l.sent))
	}
	settings(t, filepath.Join(l.home, "settings.json"), `{"statusLine":{"type":"command","command":"true"}}`)
	if out, code := l.do(t, statusInput+strings.Repeat(" ", 1<<20)); out != "" || code != 0 {
		t.Fatalf("%q %d", out, code)
	}
}

func TestStatusLineSendLimit(t *testing.T) {
	l := newLineTest(t)
	at := func(api string) string { return strings.Replace(statusInput, ":10}", ":"+api+"}", 1) }
	step := func(d time.Duration, input string, want int) {
		t.Helper()
		l.clock.add(d)
		if out, code := l.do(t, input); out != "" || code != 0 || len(l.sent) != want {
			t.Fatalf("%q %d sent %d, want %d", out, code, len(l.sent), want)
		}
	}
	step(0, `{"cost":{}}`, 0) // rate_limits 없음
	step(0, at("1"), 1)
	step(14*time.Second, at("2"), 1)
	step(time.Second, at("2"), 2)
	step(time.Minute, at("2"), 2) // 새 응답이 없으면 지난 값이다
	l.err = errors.New("no daemon")
	step(0, at("3"), 3)
	step(14*time.Second, at("3"), 3) // 실패해도 15초를 지킨다
	step(time.Second, at("3"), 4)    // 보내지 못한 값은 다시 보낸다
	l.worktree = t.TempDir()         // 다른 작업자는 따로 센다
	step(0, at("3"), 5)
	if strings.Contains(text(l.sent), secret) || strings.Contains(text(l.sent), "private") || strings.Contains(text(l.sent), "314") {
		t.Fatalf("한도 밖의 내용을 보냈다: %s", text(l.sent))
	}
	files, _ := os.ReadDir(l.run.Dir)
	for _, f := range files {
		if b, _ := os.ReadFile(filepath.Join(l.run.Dir, f.Name())); strings.Contains(f.Name()+string(b), "example") || len(b) > 24 {
			t.Fatalf("%s: %s", f.Name(), b)
		}
	}
	step(25*time.Hour, at("4"), 6)
	if files, _ := os.ReadDir(l.run.Dir); len(files) != 1 {
		t.Fatalf("오래된 표시 파일이 남았다: %d", len(files))
	}
}

func TestStatusLineSlowDaemon(t *testing.T) {
	l := newLineTest(t)
	l.run.Send = func(context.Context, []Usage) error { time.Sleep(5 * time.Second); return nil }
	start := time.Now()
	if _, code := l.do(t, statusInput); code != 0 || time.Since(start) > 2*time.Second {
		t.Fatalf("code %d after %s", code, time.Since(start))
	}
}
