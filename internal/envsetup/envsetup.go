// Package envsetup은 Cera가 쓰는 프로그램이 설치·로그인·초기화되어 있는지 확인하고, 사용자가 고른 것만 설정한다.
package envsetup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// 항목의 상태
const (
	OK      = "ok"
	Missing = "missing" // 설치 필요
	Login   = "login"   // 로그인 필요
	Init    = "init"    // 초기화 필요
)

// Item은 점검 항목 하나다. Command는 화면에 보여 줄 명령이고, 실행할 명령은 항상 Fix가 다시 정한다.
type Item struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Why      string `json:"why"`
	Required bool   `json:"required"`
	State    string `json:"state"`
	Detail   string `json:"detail,omitempty"`
	Command  string `json:"command,omitempty"` // 비어 있으면 Cera가 대신 설정할 수 없다
	Terminal bool   `json:"terminal"`          // 터미널 창에서 사용자가 마무리한다(로그인)
	Link     string `json:"link"`

	steps [][]string
}

// Checker의 필드는 테스트에서 바꾼다.
type Checker struct {
	goos   string
	look   func(name string) string // 없으면 ""
	run    func(ctx context.Context, args ...string) (string, error)
	exists func(path string) bool
	// Terminal은 터미널 창을 열어 명령을 실행한다.
	Terminal func(title string, args ...string) error

	mu sync.Mutex // 설치는 한 번에 하나만
}

func New(terminal func(title string, args ...string) error) *Checker {
	home, _ := os.UserHomeDir()
	return &Checker{
		goos: runtime.GOOS, Terminal: terminal,
		look:   func(name string) string { p, _ := exec.LookPath(name); return p },
		exists: func(path string) bool { _, err := os.Stat(path); return err == nil },
		run: func(ctx context.Context, args ...string) (string, error) {
			cmd := exec.CommandContext(ctx, args[0], args[1:]...)
			cmd.Dir = home
			cmd.Env = append(os.Environ(), "NO_COLOR=1", "NONINTERACTIVE=1")
			cmd.WaitDelay = 2 * time.Second
			hideWindow(cmd)
			out, err := cmd.CombinedOutput()
			return string(out), err
		},
	}
}

// Check는 모든 항목을 함께 확인한다. 아무것도 바꾸지 않는다.
func (c *Checker) Check(ctx context.Context) []Item {
	RefreshPath() // 방금 설치한 프로그램도 앱을 다시 켜지 않고 찾는다
	checks := []func(context.Context) Item{c.git, c.hc, c.claude, c.codex, c.skillshare}
	items := make([]Item, len(checks))
	var wg sync.WaitGroup
	for i, check := range checks {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			it := check(ctx)
			if it.State == OK {
				it.steps = nil
			}
			var lines []string
			for _, s := range it.steps {
				lines = append(lines, strings.Join(s, " "))
			}
			it.Command = strings.Join(lines, " && ")
			items[i] = it
		})
	}
	wg.Wait()
	return items
}

// Fix는 항목 하나를 지금 상태에 맞게 한 단계 설정한다. 이미 됐으면 아무것도 하지 않는다.
func (c *Checker) Fix(ctx context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, it := range c.Check(ctx) {
		if it.ID != id {
			continue
		}
		if it.State == OK {
			return nil
		}
		if len(it.steps) == 0 {
			return errors.New(it.Name + "은(는) 직접 설치해야 합니다: " + it.Link)
		}
		for _, args := range it.steps {
			args = append([]string{}, args...)
			if p := c.look(args[0]); p != "" {
				args[0] = p
			}
			if it.Terminal {
				if err := c.Terminal(it.Name, args...); err != nil {
					return err
				}
				continue
			}
			if out, err := c.run(ctx, args...); err != nil {
				return fmt.Errorf("%s: %w\n%s", strings.Join(args, " "), err, tail(out))
			}
		}
		return nil
	}
	return errors.New("모르는 항목입니다: " + id)
}

func tail(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 500 {
		r = append([]rune("…"), r[len(r)-500:]...)
	}
	return string(r)
}

// install은 없는 프로그램의 설치 방법을 채운다. Homebrew가 있을 때만 대신 설치한다.
func (c *Checker) install(it Item, args ...string) Item {
	it.State = Missing
	switch {
	case c.goos == "windows":
		it.Detail = "설치 안내를 열어 직접 설치해 주세요."
	case c.look("brew") == "":
		it.Detail = "Homebrew가 없어 자동으로 설치할 수 없습니다. 설치 안내를 열어 주세요."
	default:
		it.steps = [][]string{append([]string{"brew", "install"}, args...)}
	}
	return it
}

func (c *Checker) git(ctx context.Context) Item {
	it := Item{ID: "git", Name: "Git", Why: "작업마다 폴더를 나누고 결과를 합칩니다.", Required: true, State: OK, Link: "https://git-scm.com/downloads"}
	p := c.look("git")
	// macOS의 /usr/bin/git은 개발자 도구가 없으면 설치 창만 띄우는 껍데기다.
	if c.goos == "darwin" && (p == "" || p == "/usr/bin/git") {
		if _, err := c.run(ctx, "xcode-select", "-p"); err != nil {
			it.State = Missing
			it.Detail = "macOS 설치 창이 열립니다. 설치가 끝나면 다시 확인해 주세요."
			it.steps = [][]string{{"xcode-select", "--install"}}
		}
		return it
	}
	if p == "" {
		return c.install(it, "git")
	}
	return it
}

func (c *Checker) hc(context.Context) Item {
	it := Item{ID: "hc", Name: "Herdr (hc)", Why: "AI 작업자를 터미널에서 실행합니다.", Required: true, State: OK, Link: "https://herdr.dev/"}
	if c.look("hc") != "" {
		return it
	}
	if c.goos != "darwin" {
		it.State = Missing
		it.Detail = "설치 안내를 열어 직접 설치해 주세요."
		return it
	}
	open := []string{"open", "-a", "Herdr"}
	it.Detail = "Herdr를 한 번 실행하면 hc가 준비됩니다. 열린 뒤 다시 확인해 주세요."
	if c.exists("/Applications/Herdr.app") {
		it.State = Missing
		it.steps = [][]string{open}
		return it
	}
	detail := it.Detail
	it = c.install(it, "--cask", "herdr-app")
	if len(it.steps) > 0 {
		it.Detail = detail
		it.steps = append(it.steps, open)
	}
	return it
}

func (c *Checker) claude(ctx context.Context) Item {
	it := Item{ID: "claude", Name: "Claude Code", Why: "계획을 세우고 코드를 쓰고 리뷰합니다.", Required: true, State: OK, Link: "https://claude.com/product/claude-code"}
	if c.look("claude") == "" {
		return c.install(it, "--cask", "claude-code")
	}
	out, _ := c.run(ctx, "claude", "auth", "status", "--json")
	var st struct {
		LoggedIn *bool `json:"loggedIn"`
	}
	if i := strings.Index(out, "{"); i >= 0 {
		_ = json.NewDecoder(strings.NewReader(out[i:])).Decode(&st)
	}
	switch {
	case st.LoggedIn == nil:
		it.Detail = "설치됨 · 로그인 상태는 확인하지 못했습니다."
	case !*st.LoggedIn:
		it.State, it.Terminal, it.steps = Login, true, [][]string{{"claude", "auth", "login"}}
	}
	return it
}

func (c *Checker) codex(ctx context.Context) Item {
	it := Item{ID: "codex", Name: "Codex", Why: "Codex에도 작업을 맡길 때 필요합니다.", State: OK, Link: "https://github.com/openai/codex"}
	if c.look("codex") == "" {
		return c.install(it, "--cask", "codex")
	}
	out, err := c.run(ctx, "codex", "login", "status")
	if err != nil {
		if strings.Contains(strings.ToLower(out), "not logged in") {
			it.State, it.Terminal, it.steps = Login, true, [][]string{{"codex", "login"}}
		} else {
			it.Detail = "설치됨 · 로그인 상태는 확인하지 못했습니다."
		}
	}
	return it
}

func (c *Checker) skillshare(ctx context.Context) Item {
	it := Item{ID: "skillshare", Name: "skillshare", Why: "여러 AI 도구의 스킬을 함께 관리합니다.", State: OK, Link: "https://github.com/runkids/skillshare"}
	if c.look("skillshare") == "" {
		return c.install(it, "skillshare")
	}
	out, err := c.run(ctx, "skillshare", "status", "-g", "--json")
	if err == nil {
		return it
	}
	if !strings.Contains(out, "config not found") {
		it.Detail = "설치됨 · 상태를 확인하지 못했습니다."
		return it
	}
	var targets []string
	for _, name := range []string{"claude", "codex", "opencode"} {
		if c.look(name) != "" {
			targets = append(targets, name)
		}
	}
	it.State = Init
	if len(targets) == 0 {
		it.Detail = "Claude Code나 Codex를 먼저 설치해 주세요."
		return it
	}
	it.Detail = "공유할 스킬을 넣을 빈 폴더를 만들고 " + strings.Join(targets, ", ") + "에 연결합니다. 기존 스킬은 옮기거나 지우지 않습니다."
	it.steps = [][]string{{"skillshare", "init", "--no-copy", "--no-git", "--no-skill", "--targets", strings.Join(targets, ",")}}
	return it
}
