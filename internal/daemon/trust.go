package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/hc"
)

// 에이전트가 처음 여는 폴더에서 띄우는 "이 폴더를 신뢰할까요?" 창. 기본 선택이 "아니오(종료)"라서
// 여기서 Enter가 들어가면 작업을 시작하지도 않고 끝난다.
var trustPrompt = regexp.MustCompile(`(?i)trust this (folder|repository)\?|do you trust the (files|contents)`)

// claudeTrusted는 Claude Code가 이 폴더(또는 상위 폴더)를 신뢰하는지 ~/.claude.json에서 읽는다(쓰지 않는다).
func claudeTrusted(dir string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	b, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		return false
	}
	var cfg struct {
		Projects map[string]struct {
			Trusted bool `json:"hasTrustDialogAccepted"`
		} `json:"projects"`
	}
	if json.Unmarshal(b, &cfg) != nil {
		return false
	}
	for p := filepath.Clean(dir); ; {
		for k, v := range cfg.Projects {
			if v.Trusted && sameProject(k, p) {
				return true
			}
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		p = parent
	}
}

// screenShowsTrust는 터미널 화면에 신뢰 창이 떠 있는지 본다.
func (d *Daemon) screenShowsTrust(ctx context.Context, address string) bool {
	c, err := (&hcRuntime{d: d}).client()
	if err != nil {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	screen, err := c.Read(cctx, address, 0)
	return err == nil && trustPrompt.MatchString(screenText(screen))
}

func (d *Daemon) trustRoutes(s *api.Server) {
	// terminal.tail {address, rm}: cera 터미널의 마지막 화면 몇 줄. rm이면 끝난 터미널을 지운다(끝난 이유를 보여 준 뒤 정리).
	s.Handle("terminal.tail", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Address string `json:"address"`
			Rm      bool   `json:"rm"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		hcc, err := (&hcRuntime{d: d}).client()
		if err != nil {
			return nil, api.Errorf("hc_unavailable", "%v", err)
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		t, err := d.ceraTerminal(cctx, hcc, in.Address, false)
		if err != nil {
			return nil, err
		}
		raw, err := hcc.Read(cctx, in.Address, 60)
		if err != nil {
			return nil, err
		}
		var lines []string
		for _, l := range strings.Split(screenText(raw), "\n") {
			l = strings.TrimSpace(l)
			if l != "" && !strings.HasPrefix(l, "──") && !strings.HasPrefix(l, "╌") {
				lines = append(lines, l)
			}
		}
		if len(lines) > 4 {
			lines = lines[len(lines)-4:]
		}
		if in.Rm && t.State == "finished" {
			_ = hcc.Rm(cctx, in.Address)
		}
		return map[string]any{"lines": lines, "state": t.State}, nil
	})
}

// screenText는 hc terminal.read 결과에서 글자만 꺼낸다(문자열 또는 {text|lines}).
func screenText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		Text  string   `json:"text"`
		Lines []string `json:"lines"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		if obj.Text != "" {
			return obj.Text
		}
		return strings.Join(obj.Lines, "\n")
	}
	return string(raw)
}

// trustKind는 화면에서 신뢰 창을 보고 데몬이 붙인 막힘 종류다(에이전트가 보고한 상태가 아니다).
const trustKind = "trust"

// watchTrust는 cera가 띄운 터미널 중 에이전트 상태 보고가 없는 것의 화면을 살펴, 폴더 신뢰 창이 떠 있으면
// 막힘(blocked, kind=trust)으로 표시한다. Codex 등은 신뢰 창에서 아직 상태를 보고하지 않아서
// 엔진과 화면이 막힘을 모르고 배너도 뜨지 않았다. 창이 사라지면 hc의 실제 상태로 되돌린다.
func (d *Daemon) watchTrust(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		d.mu.Lock()
		c := d.hcc
		var cand []hc.Terminal
		for _, term := range d.terms {
			if term.State != "live" || term.Labels["cera.project"] == "" {
				continue
			}
			if term.Status == nil || term.Status.Kind == trustKind || term.Status.State == "idle" {
				cand = append(cand, term)
			}
		}
		d.mu.Unlock()
		if c == nil {
			continue
		}
		for _, term := range cand {
			rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			raw, err := c.Read(rctx, term.Address, 0)
			cancel()
			if err != nil {
				continue
			}
			showing := trustPrompt.MatchString(screenText(raw))
			marked := term.Status != nil && term.Status.Kind == trustKind
			switch {
			case showing && !marked:
				term.Status = &hc.Status{State: "blocked", Kind: trustKind, Msg: "폴더 신뢰 확인", App: term.Agent}
			case !showing && marked:
				gctx, cancel := context.WithTimeout(ctx, 3*time.Second)
				fresh, err := c.Get(gctx, term.Address)
				cancel()
				if err != nil {
					continue
				}
				if fresh.Status != nil && fresh.Status.Kind == "" && fresh.Status.State == "blocked" {
					fresh.Status.Kind = "permission"
				}
				term = fresh
			default:
				continue
			}
			d.mu.Lock()
			if cur, ok := d.terms[term.Address]; !ok || cur.State != "live" {
				d.mu.Unlock()
				continue
			}
			d.terms[term.Address] = term
			d.broadcastLocked(liveEvent{Type: "terminal", Terminal: &term}, term.Labels["cera.project"])
			d.mu.Unlock()
			d.workerChanged(term, true)
		}
	}
}

// keepTrustMark는 hc에서 새로 읽은 터미널에 상태가 없을 때, 데몬이 붙인 신뢰 막힘 표시를 유지한다
// (화면이 바뀌면 watchTrust가 지운다). 깜빡임을 막는다.
func keepTrustMark(old, fresh hc.Terminal) hc.Terminal {
	if fresh.Status == nil && old.Status != nil && old.Status.Kind == trustKind && fresh.State == "live" {
		fresh.Status = old.Status
	}
	return fresh
}
