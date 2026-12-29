package envsetup

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

// fake는 설치된 프로그램과 명령 결과를 흉내 낸다. 진짜 명령은 실행하지 않는다.
type fake struct {
	have  []string
	out   map[string]string // 명령 → 출력. 여기 있으면 실패로 끝난다
	ran   []string
	terms []string
}

func (f *fake) checker(goos string) *Checker {
	c := New(func(_ string, args ...string) error { f.terms = append(f.terms, strings.Join(args, " ")); return nil })
	c.goos = goos
	c.exists = func(string) bool { return false }
	c.look = func(n string) string {
		if slices.Contains(f.have, n) {
			return n
		}
		return ""
	}
	c.run = func(_ context.Context, args ...string) (string, error) {
		line := strings.Join(args, " ")
		if out, ok := f.out[line]; ok {
			return out, errors.New("exit status 1")
		}
		if !strings.Contains(line, "status") {
			f.ran = append(f.ran, line)
		}
		if strings.HasPrefix(line, "claude auth status") {
			return `{"loggedIn":true}`, nil
		}
		return "", nil
	}
	return c
}

func states(items []Item) map[string]Item {
	m := map[string]Item{}
	for _, it := range items {
		m[it.ID] = it
	}
	return m
}

func TestReadyEnvironment(t *testing.T) {
	f := &fake{have: []string{"git", "hc", "claude", "codex", "skillshare", "brew"}}
	for _, it := range f.checker("darwin").Check(t.Context()) {
		if it.State != OK || it.Command != "" {
			t.Errorf("%+v", it)
		}
	}
}

func TestMissingPrograms(t *testing.T) {
	f := &fake{have: []string{"git", "brew"}}
	c := f.checker("darwin")
	m := states(c.Check(t.Context()))
	for id, want := range map[string]string{
		"hc":         "brew install --cask herdr-app && open -a Herdr",
		"claude":     "brew install --cask claude-code",
		"codex":      "brew install --cask codex",
		"skillshare": "brew install skillshare",
	} {
		if m[id].State != Missing || m[id].Command != want {
			t.Errorf("%s = %+v", id, m[id])
		}
	}
	if len(f.ran) != 0 {
		t.Fatalf("확인만 했는데 실행함: %v", f.ran)
	}
	if err := c.Fix(t.Context(), "hc"); err != nil || !slices.Equal(f.ran, []string{"brew install --cask herdr-app", "open -a Herdr"}) {
		t.Fatalf("fix = %v %v", err, f.ran)
	}
	if c.Fix(t.Context(), "rm -rf /") == nil {
		t.Fatal("모르는 항목을 받아들임")
	}
}

func TestNoAutomaticInstaller(t *testing.T) {
	for _, goos := range []string{"darwin", "windows", "linux"} {
		f := &fake{have: []string{"git"}}
		if goos == "windows" {
			f.have = append(f.have, "brew")
		}
		c := f.checker(goos)
		it := states(c.Check(t.Context()))["claude"]
		if it.State != Missing || it.Command != "" || it.Detail == "" || c.Fix(t.Context(), "claude") == nil || len(f.ran) != 0 {
			t.Errorf("%s: %+v %v", goos, it, f.ran)
		}
	}
}

func TestLoginAndInit(t *testing.T) {
	f := &fake{have: []string{"git", "hc", "claude", "codex", "skillshare"}, out: map[string]string{
		"claude auth status --json":   "notice\n{\"loggedIn\":false}\n",
		"codex login status":          "Not logged in\n",
		"skillshare status -g --json": "✗ config not found: run 'skillshare init' first",
	}}
	c := f.checker("darwin")
	m := states(c.Check(t.Context()))
	if m["claude"].State != Login || m["codex"].State != Login || !m["claude"].Terminal || m["skillshare"].State != Init {
		t.Fatalf("%+v", m)
	}
	for _, id := range []string{"claude", "codex", "skillshare"} {
		if err := c.Fix(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(f.terms, []string{"claude auth login", "codex login"}) || len(f.ran) != 1 || !strings.HasSuffix(f.ran[0], "--targets claude,codex") {
		t.Fatalf("terms %v ran %v", f.terms, f.ran)
	}
	// 상태를 읽지 못한 것과 로그인하지 않은 것은 구분한다.
	f.out = map[string]string{"claude auth status --json": "unknown command", "codex login status": "timeout", "skillshare status -g --json": "disk error"}
	for _, it := range c.Check(t.Context()) {
		if it.State != OK {
			t.Errorf("%+v", it)
		}
	}
}

func TestGitShimAndFailedInstall(t *testing.T) {
	f := &fake{have: []string{"brew"}, out: map[string]string{"xcode-select -p": "error", "brew install skillshare": strings.Repeat("x", 900) + "no network"}}
	c := f.checker("darwin")
	if it := states(c.Check(t.Context()))["git"]; it.State != Missing || it.Command != "xcode-select --install" {
		t.Fatalf("%+v", it)
	}
	if err := c.Fix(t.Context(), "skillshare"); err == nil || !strings.Contains(err.Error(), "no network") || len(err.Error()) > 700 {
		t.Fatalf("err = %v", err)
	}
}

func TestPath(t *testing.T) {
	if os.PathListSeparator != ':' {
		t.Skip("Unix PATH")
	}
	if got := mergePath("/usr/bin:/bin", "/opt/x", "/bin", "", "rel"); got != "/usr/bin:/bin:/opt/x" {
		t.Error(got)
	}
	if got := markedPath("welcome\n" + pathMark + "/a:/b\nbye\n"); got != "/a:/b" {
		t.Error(got)
	}
	if markedPath("nothing") != "" {
		t.Error("PATH가 없는데 찾음")
	}
}
