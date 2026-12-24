// Package meter는 작업자 대화 기록 파일에서 토큰 사용량을 읽는다(설계 8장).
//
// 단위는 Claude 방식으로 맞춘다: Input은 캐시를 뺀 입력, CacheWrite·CacheRead·Output은 따로.
package meter

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Usage는 한 세션(또는 여러 세션 합)의 토큰 사용량이다.
type Usage struct {
	Model      string `json:"model,omitempty"`
	Input      int64  `json:"input"`
	CacheWrite int64  `json:"cache_write"`
	CacheRead  int64  `json:"cache_read"`
	Output     int64  `json:"output"`
}

// Total은 모델이 처리한 토큰 전체(캐시 포함)다.
func (u Usage) Total() int64 { return u.Input + u.CacheWrite + u.CacheRead + u.Output }

func (u *Usage) add(o Usage) {
	u.Input += o.Input
	u.CacheWrite += o.CacheWrite
	u.CacheRead += o.CacheRead
	u.Output += o.Output
	if o.Model != "" {
		u.Model = o.Model
	}
}

// Session은 찾은 기록 파일 하나의 결과다.
type Session struct {
	ID    string `json:"id"`
	Path  string `json:"path"`
	Usage Usage  `json:"usage"`
}

// Limits는 Codex 기록의 사용 한도(5시간·주간)다.
type Limits struct {
	PrimaryPercent   float64 `json:"primary_percent"`
	PrimaryWindowMin int     `json:"primary_window_min"`
	PrimaryResets    int64   `json:"primary_resets_at"`
	WeeklyPercent    float64 `json:"weekly_percent"`
	WeeklyResets     int64   `json:"weekly_resets_at"`
	SeenMs           int64   `json:"seen_ms"`
}

const maxLine = 16 << 20

func scan(path string, fn func(line []byte) bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		if !fn(sc.Bytes()) {
			break
		}
	}
	err = sc.Err()
	if errors.Is(err, bufio.ErrTooLong) {
		return nil // 아주 긴 줄(첨부 등) 뒤는 건너뛴다
	}
	return err
}

// ---- Claude Code ----

// ClaudeHome은 기본 ~/.claude 다.
func ClaudeHome() string {
	if v := os.Getenv("CLAUDE_CONFIG_DIR"); v != "" {
		return v
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".claude")
}

// Claude는 --session-id로 정한 세션의 기록(~/.claude/projects/*/<sid>.jsonl)을 읽는다.
// 스트리밍 중 같은 메시지가 여러 줄로 남으므로 message.id 마다 마지막 사용량만 센다.
func Claude(home, sid string) (Session, bool, error) {
	if sid == "" || strings.ContainsAny(sid, `/\*?[`) {
		return Session{}, false, nil
	}
	matches, err := filepath.Glob(filepath.Join(home, "projects", "*", sid+".jsonl"))
	if err != nil || len(matches) == 0 {
		return Session{}, false, err
	}
	s := Session{ID: sid, Path: matches[0]}
	type msgUsage struct {
		model string
		u     Usage
	}
	byID := map[string]msgUsage{}
	var order []string
	err = scan(matches[0], func(line []byte) bool {
		if !strings.Contains(string(line), `"usage"`) {
			return true
		}
		var rec struct {
			Type    string `json:"type"`
			Message struct {
				ID    string `json:"id"`
				Model string `json:"model"`
				Usage *struct {
					Input      int64 `json:"input_tokens"`
					CacheWrite int64 `json:"cache_creation_input_tokens"`
					CacheRead  int64 `json:"cache_read_input_tokens"`
					Output     int64 `json:"output_tokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &rec) != nil || rec.Type != "assistant" || rec.Message.Usage == nil || rec.Message.ID == "" {
			return true
		}
		mu := rec.Message.Usage
		if _, ok := byID[rec.Message.ID]; !ok {
			order = append(order, rec.Message.ID)
		}
		byID[rec.Message.ID] = msgUsage{rec.Message.Model, Usage{Input: mu.Input, CacheWrite: mu.CacheWrite, CacheRead: mu.CacheRead, Output: mu.Output}}
		return true
	})
	if err != nil {
		return Session{}, false, err
	}
	for _, id := range order {
		m := byID[id]
		if m.model == "<synthetic>" {
			continue
		}
		m.u.Model = m.model
		s.Usage.add(m.u)
	}
	return s, true, nil
}

// ---- Codex ----

// CodexHome은 기본 ~/.codex 다.
func CodexHome() string {
	if v := os.Getenv("CODEX_HOME"); v != "" {
		return v
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".codex")
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if os.PathSeparator == '\\' {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// Codex는 cwd가 worktree인 세션을 since 이후에서 모두 찾아 합친다(작업마다 worktree가 따로라 하나로 정해진다).
// Codex는 세션 ID를 지정할 수 없어서 기록 첫 줄 session_meta의 cwd·시각으로 잇는다.
// 세션마다 마지막 token_count의 누적값을 쓰고, input_tokens에서 캐시 읽기를 뺀다.
func Codex(home, cwd string, since time.Time) ([]Session, *Limits, error) {
	if cwd == "" {
		return nil, nil, nil
	}
	var files []string
	for d := since.Add(-24 * time.Hour); !d.After(time.Now().Add(24 * time.Hour)); d = d.Add(24 * time.Hour) {
		dir := filepath.Join(home, "sessions", d.Format("2006"), d.Format("01"), d.Format("02"))
		m, _ := filepath.Glob(filepath.Join(dir, "rollout-*.jsonl"))
		files = append(files, m...)
	}
	sort.Strings(files)
	var out []Session
	var lim *Limits
	cutoff := since.Add(-time.Minute)
	for _, f := range files {
		if st, err := os.Stat(f); err != nil || st.ModTime().Before(cutoff) {
			continue
		}
		s, l, ok, err := codexFile(f, cwd, cutoff)
		if err != nil || !ok {
			continue
		}
		out = append(out, s)
		if l != nil && (lim == nil || l.SeenMs >= lim.SeenMs) {
			lim = l
		}
	}
	return out, lim, nil
}

func codexFile(path, cwd string, cutoff time.Time) (Session, *Limits, bool, error) {
	var s Session
	var lim *Limits
	first, match := true, false
	err := scan(path, func(line []byte) bool {
		var rec struct {
			Timestamp time.Time       `json:"timestamp"`
			Type      string          `json:"type"`
			Payload   json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(line, &rec) != nil {
			return !first
		}
		if first {
			first = false
			var meta struct {
				ID        string    `json:"id"`
				Cwd       string    `json:"cwd"`
				Timestamp time.Time `json:"timestamp"`
			}
			if rec.Type != "session_meta" || json.Unmarshal(rec.Payload, &meta) != nil {
				return false
			}
			if !samePath(meta.Cwd, cwd) || meta.Timestamp.Before(cutoff) {
				return false
			}
			match, s.ID, s.Path = true, meta.ID, path
			return true
		}
		switch rec.Type {
		case "turn_context":
			var tc struct {
				Model string `json:"model"`
			}
			if json.Unmarshal(rec.Payload, &tc) == nil && tc.Model != "" {
				s.Usage.Model = tc.Model
			}
		case "event_msg":
			if !strings.Contains(string(rec.Payload), `"token_count"`) {
				return true
			}
			var ev struct {
				Type string `json:"type"`
				Info *struct {
					Total struct {
						Input      int64 `json:"input_tokens"`
						Cached     int64 `json:"cached_input_tokens"`
						CacheWrite int64 `json:"cache_write_input_tokens"`
						Output     int64 `json:"output_tokens"`
					} `json:"total_token_usage"`
				} `json:"info"`
				Rate *struct {
					Primary *struct {
						Used   float64 `json:"used_percent"`
						Window int     `json:"window_minutes"`
						Resets int64   `json:"resets_at"`
					} `json:"primary"`
					Secondary *struct {
						Used   float64 `json:"used_percent"`
						Resets int64   `json:"resets_at"`
					} `json:"secondary"`
				} `json:"rate_limits"`
			}
			if json.Unmarshal(rec.Payload, &ev) != nil || ev.Type != "token_count" {
				return true
			}
			if ev.Info != nil {
				t := ev.Info.Total
				in := t.Input - t.Cached - t.CacheWrite
				if in < 0 {
					in = 0
				}
				s.Usage = Usage{Model: s.Usage.Model, Input: in, CacheWrite: t.CacheWrite, CacheRead: t.Cached, Output: t.Output}
			}
			if ev.Rate != nil && ev.Rate.Primary != nil {
				l := &Limits{PrimaryPercent: ev.Rate.Primary.Used, PrimaryWindowMin: ev.Rate.Primary.Window, PrimaryResets: ev.Rate.Primary.Resets, SeenMs: rec.Timestamp.UnixMilli()}
				if ev.Rate.Secondary != nil {
					l.WeeklyPercent, l.WeeklyResets = ev.Rate.Secondary.Used, ev.Rate.Secondary.Resets
				}
				lim = l
			}
		}
		return true
	})
	return s, lim, match, err
}
