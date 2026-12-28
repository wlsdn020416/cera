// Package skillshare는 AI 도구마다 어떤 스킬이 있는지 모으고 skillshare CLI로 동기화한다.
// https://github.com/runkids/skillshare (MIT). 스킬 원본과 배포는 skillshare가 맡고 Cera는 보여 주고 실행만 한다.
package skillshare

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wlsdn020416/cera/internal/claudeinv"
)

// ErrChanged는 미리보기를 본 뒤에 바뀔 내용이 달라졌다는 뜻이다.
var ErrChanged = errors.New("그사이 바뀔 내용이 달라졌습니다. 다시 확인해 주세요")

// 칸의 상태. 빈 값이면 그 도구에 없다.
const (
	Shared = "shared" // skillshare가 넣은 것
	Local  = "local"  // 직접 둔 폴더
	Plugin = "plugin" // 켜 둔 Claude 플러그인에 들어 있음
)

// Skill은 표의 한 줄이다. In은 도구 이름(claude, codex, opencode) → 상태.
type Skill struct {
	Name string            `json:"name"`
	In   map[string]string `json:"in"`
}

// Change는 동기화하면 일어날 일 하나다.
type Change struct {
	Target string `json:"target"`
	Name   string `json:"name"`
	Action string `json:"action"` // add | update | remove | keep(직접 둔 폴더라 건드리지 않음)
}

// View는 설정창에 보여 줄 내용이다.
type View struct {
	Installed  bool     `json:"installed"`
	Configured bool     `json:"configured"`
	Version    string   `json:"version,omitempty"`
	Source     string   `json:"source,omitempty"`
	Skills     []Skill  `json:"skills"`
	Changes    []Change `json:"changes"`
	Key        string   `json:"key"` // Changes의 지문. Sync에 그대로 넘긴다.
	Error      string   `json:"error,omitempty"`
	Warnings   []string `json:"warnings"`
}

// Client는 CLI를 실행한다. 테스트에서는 run과 home을 바꾼다.
type Client struct {
	mu     sync.Mutex
	home   string
	claude string
	codex  string
	run    func(ctx context.Context, args ...string) ([]byte, error)
}

func New() *Client {
	home, _ := os.UserHomeDir()
	codex := os.Getenv("CODEX_HOME")
	if codex == "" {
		codex = filepath.Join(home, ".codex")
	}
	return &Client{home: home, claude: claudeinv.Home(), codex: codex, run: run}
}

var errMissing = errors.New("skillshare가 설치되어 있지 않습니다")

func find() string {
	if p, err := exec.LookPath("skillshare"); err == nil {
		return p
	}
	if runtime.GOOS == "windows" {
		return ""
	}
	// 앱에서 뜬 데몬은 로그인 셸의 PATH를 받지 못하므로 흔한 설치 위치를 직접 본다.
	home, _ := os.UserHomeDir()
	for _, p := range []string{filepath.Join(home, ".local", "bin", "skillshare"), "/opt/homebrew/bin/skillshare", "/usr/local/bin/skillshare"} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	return ""
}

func run(ctx context.Context, args ...string) ([]byte, error) {
	exe := find()
	if exe == "" {
		return nil, errMissing
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	hideWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	return out, failure(err, out, stderr.Bytes())
}

// failure는 CLI가 남긴 설명을 오류로 쓴다. --json이어도 오류를 그냥 글자로 내는 명령이 있다.
func failure(err error, stdout, stderr []byte) error {
	if err == nil {
		return nil
	}
	var fail struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(stdout, &fail) == nil && fail.Error != "" {
		return errors.New(fail.Error)
	}
	for _, b := range [][]byte{stderr, stdout} {
		if msg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(b)), "✗")); msg != "" {
			return errors.New(msg)
		}
	}
	return err
}

// Load는 표와 바뀔 내용을 읽는다. 파일은 바꾸지 않는다.
// CLI가 없거나 실패해도 표는 폴더를 직접 읽어 채운다.
func (c *Client) Load(ctx context.Context) View {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.load(ctx)
}

func (c *Client) load(ctx context.Context) View {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	v := View{Skills: []Skill{}, Changes: []Change{}, Warnings: []string{}}
	dirs := map[string][]string{
		"claude":   {filepath.Join(c.claude, "skills")},
		"codex":    {filepath.Join(c.codex, "skills"), filepath.Join(c.home, ".agents", "skills")},
		"opencode": {filepath.Join(c.home, ".config", "opencode", "skills")},
	}
	var status struct {
		Version string `json:"version"`
		Source  struct {
			Path string `json:"path"`
		} `json:"source"`
		Targets []struct {
			Name string `json:"name"`
			Path string `json:"path"`
		} `json:"targets"`
	}
	b, err := c.run(ctx, "status", "-g", "--json")
	v.Installed = !errors.Is(err, errMissing)
	if err == nil {
		err = json.Unmarshal(b, &status)
	}
	switch {
	case err == nil:
		v.Configured, v.Version, v.Source = true, status.Version, status.Source.Path
		for _, t := range status.Targets {
			if known, ok := dirs[t.Name]; ok && t.Path != "" {
				dirs[t.Name] = append(known, t.Path)
			}
		}
		if v.Changes, err = c.diff(ctx); err != nil {
			v.Changes, v.Error = []Change{}, err.Error()
		}
	case v.Installed && !strings.Contains(err.Error(), "config not found"):
		v.Error = err.Error()
	}
	v.Key = fingerprint(v.Changes)
	v.Skills = c.table(dirs, v.Source)
	return v
}

// Sync는 key가 지금 바뀔 내용과 같을 때만 동기화한다. --force는 쓰지 않으므로 직접 둔 폴더는 남는다.
func (c *Client) Sync(ctx context.Context, key string) (View, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	changes, err := c.diff(ctx)
	if err != nil {
		return View{}, err
	}
	if key == "" || key != fingerprint(changes) {
		return View{}, ErrChanged
	}
	b, err := c.run(ctx, "sync", "-g", "--json")
	if err != nil {
		return View{}, err
	}
	var res struct {
		Details []struct {
			Name     string   `json:"name"`
			Error    string   `json:"error"`
			Warnings []string `json:"warnings"`
		} `json:"details"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return View{}, fmt.Errorf("skillshare 결과를 읽지 못했습니다: %w", err)
	}
	v := c.load(ctx)
	for _, d := range res.Details {
		if d.Error != "" {
			v.Warnings = append(v.Warnings, d.Name+": "+d.Error)
		}
		for _, w := range d.Warnings {
			if !strings.Contains(w, "kept local:") { // 미리보기의 keep으로 이미 보여 줬다
				v.Warnings = append(v.Warnings, w)
			}
		}
	}
	return v, nil
}

func (c *Client) diff(ctx context.Context) ([]Change, error) {
	b, err := c.run(ctx, "diff", "-g", "--json")
	if err != nil {
		return nil, err
	}
	var res struct {
		Targets []struct {
			Name  string `json:"name"`
			Items []struct {
				Action string `json:"action"`
				Name   string `json:"name"`
				Reason string `json:"reason"`
				Sync   bool   `json:"is_sync"`
			} `json:"items"`
		} `json:"targets"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return nil, fmt.Errorf("skillshare 결과를 읽지 못했습니다: %w", err)
	}
	out := []Change{}
	for _, t := range res.Targets {
		for _, it := range t.Items {
			if !it.Sync {
				continue
			}
			action := it.Action
			if action == "modify" {
				action = "update"
				if strings.HasPrefix(it.Reason, "local copy") {
					action = "keep"
				}
			}
			out = append(out, Change{Target: t.Name, Name: it.Name, Action: action})
		}
	}
	// CLI가 주는 순서는 매번 다를 수 있다.
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		return a.Action < b.Action
	})
	return out, nil
}

func fingerprint(changes []Change) string {
	b, _ := json.Marshal(changes)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (c *Client) table(dirs map[string][]string, source string) []Skill {
	rows := map[string]map[string]string{}
	put := func(name, tool, state string) {
		if rows[name] == nil {
			rows[name] = map[string]string{}
		}
		// 같은 스킬이 두 곳에 있으면 skillshare가 넣은 쪽을 보여 준다.
		if old := rows[name][tool]; old == "" || state == Shared {
			rows[name][tool] = state
		}
	}
	root, err := filepath.EvalSymlinks(source)
	if source == "" || err != nil {
		root = ""
	}
	for tool, list := range dirs {
		seen := map[string]bool{}
		for _, dir := range list {
			if seen[dir] {
				continue
			}
			seen[dir] = true
			managed := manifest(dir)
			ents, _ := os.ReadDir(dir)
			for _, e := range ents {
				name := e.Name()
				// synced는 claude.ai 계정이 관리하는 스킬이다.
				if strings.HasPrefix(name, ".") || (tool == "claude" && name == "synced") {
					continue
				}
				path := filepath.Join(dir, name)
				if _, err := os.Stat(filepath.Join(path, "SKILL.md")); err != nil {
					continue
				}
				state := Local
				if managed[name] || inside(root, path) {
					state = Shared
				}
				put(name, tool, state)
			}
		}
	}
	for _, p := range claudeinv.Load(c.claude, "").Plugins {
		if p.Enabled {
			for _, s := range p.Skills {
				put(s, "claude", Plugin)
			}
		}
	}
	out := make([]Skill, 0, len(rows))
	for name, in := range rows {
		out = append(out, Skill{Name: name, In: in})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func manifest(dir string) map[string]bool {
	var m struct {
		Managed map[string]string `json:"managed"`
	}
	out := map[string]bool{}
	if b, err := os.ReadFile(filepath.Join(dir, ".skillshare-manifest.json")); err == nil && json.Unmarshal(b, &m) == nil {
		for name := range m.Managed {
			out[name] = true
		}
	}
	return out
}

func inside(root, path string) bool {
	if root == "" {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, real)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
