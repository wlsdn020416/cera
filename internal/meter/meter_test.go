package meter

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeDedupesStreamedMessages(t *testing.T) {
	home := t.TempDir()
	sid := "11111111-2222-3333-4444-555555555555"
	write(t, filepath.Join(home, "projects", "C--x-wt-t1", sid+".jsonl"),
		`{"type":"user","message":{"content":"hi"}}
{"type":"assistant","message":{"id":"m1","model":"claude-sonnet-5-6","usage":{"input_tokens":3,"cache_creation_input_tokens":100,"cache_read_input_tokens":0,"output_tokens":5}}}
{"type":"assistant","message":{"id":"m1","model":"claude-sonnet-5-6","usage":{"input_tokens":3,"cache_creation_input_tokens":100,"cache_read_input_tokens":0,"output_tokens":40}}}
{"type":"assistant","message":{"id":"m2","model":"claude-sonnet-5-6","usage":{"input_tokens":2,"cache_creation_input_tokens":10,"cache_read_input_tokens":100,"output_tokens":7}}}
{"type":"assistant","message":{"id":"m3","model":"<synthetic>","usage":{"input_tokens":0,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0}}}
`)
	s, ok, err := Claude(home, sid)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	want := Usage{Model: "claude-sonnet-5-6", Input: 5, CacheWrite: 110, CacheRead: 100, Output: 47}
	if s.Usage != want {
		t.Fatalf("usage = %+v, want %+v", s.Usage, want)
	}
	if _, ok, _ := Claude(home, "../evil"); ok {
		t.Fatal("path-like session id must not match")
	}
}

func TestCodexMatchesWorktreeAndUsesLastTotal(t *testing.T) {
	home := t.TempDir()
	start := time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC)
	day := filepath.Join(home, "sessions", "2026", "12", "24")
	wt := `C:\p\.cera\worktrees\t3`
	lookup := `c:\P\.cera\worktrees\t3\`
	other := `C:\p\.cera\worktrees\t4`
	if os.PathSeparator != '\\' {
		wt = filepath.Join(home, ".cera", "worktrees", "t3")
		lookup = wt + "/"
		other = filepath.Join(home, ".cera", "worktrees", "t4")
	}
	meta := func(id, cwd string, ts time.Time) string {
		return `{"timestamp":"` + ts.Format(time.RFC3339) + `","type":"session_meta","payload":{"id":"` + id + `","timestamp":"` + ts.Format(time.RFC3339) + `","cwd":` + quote(cwd) + `}}` + "\n"
	}
	tok := func(in, cached, out int) string {
		return `{"timestamp":"2026-12-24T03:10:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":` + itoa(in) + `,"cached_input_tokens":` + itoa(cached) + `,"cache_write_input_tokens":0,"output_tokens":` + itoa(out) + `}},"rate_limits":{"primary":{"used_percent":80,"window_minutes":300,"resets_at":1},"secondary":{"used_percent":87,"resets_at":2}}}}` + "\n"
	}
	write(t, filepath.Join(day, "rollout-a.jsonl"), meta("a", wt, start.Add(time.Minute))+
		`{"type":"turn_context","payload":{"model":"gpt-6.3-astra"}}`+"\n"+tok(1000, 900, 10)+tok(5000, 4000, 50))
	write(t, filepath.Join(day, "rollout-b.jsonl"), meta("b", other, start.Add(time.Minute))+tok(9, 0, 9))
	write(t, filepath.Join(day, "rollout-c.jsonl"), meta("c", wt, start.Add(-time.Hour))+tok(9, 0, 9))
	ss, lim, err := Codex(home, lookup, start)
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 || ss[0].ID != "a" {
		t.Fatalf("sessions = %+v", ss)
	}
	want := Usage{Model: "gpt-6.3-astra", Input: 1000, CacheRead: 4000, Output: 50}
	if ss[0].Usage != want {
		t.Fatalf("usage = %+v, want %+v", ss[0].Usage, want)
	}
	if lim == nil || lim.PrimaryPercent != 80 || lim.WeeklyPercent != 87 {
		t.Fatalf("limits = %+v", lim)
	}
}

func quote(s string) string {
	out := []byte{'"'}
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' || s[i] == '"' {
			out = append(out, '\\')
		}
		out = append(out, s[i])
	}
	return string(append(out, '"'))
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
