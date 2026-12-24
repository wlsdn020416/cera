package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/hc"
)

// 세션 터미널: 사람이 앱에서 직접 띄우는 에이전트·셸 터미널(작업과 무관). 라벨 cera.session=1.

// SessionSpec은 새 터미널 창에서 고른 값이다.
type SessionSpec struct {
	Project    string `json:"project"`
	Agent      string `json:"agent"`      // claude | codex | shell
	Model      string `json:"model"`      // claude: opus|sonnet|haiku|"" , codex: 모델 이름 또는 ""
	Effort     string `json:"effort"`     // codex: low|medium|high|"" , claude: low|medium|high|xhigh|max|""
	Permission string `json:"permission"` // claude: default|acceptEdits|auto|plan|""
	Name       string `json:"name"`
	Prompt     string `json:"prompt"` // 첫 지시(선택)
}

var (
	safeWord   = regexp.MustCompile(`^[A-Za-z0-9._\-\[\]]{0,64}$`)
	claudePerm = []string{"", "default", "acceptEdits", "auto", "plan"}
	efforts    = []string{"", "low", "medium", "high", "xhigh", "max"}
)

// sessionArgv는 고른 값으로 실행 명령을 만든다.
func sessionArgv(s SessionSpec) ([]string, error) {
	if !safeWord.MatchString(s.Model) || !slices.Contains(efforts, s.Effort) {
		return nil, api.Errorf("bad_params", "bad model or effort")
	}
	prompt := strings.TrimSpace(s.Prompt)
	if strings.ContainsAny(prompt, "\r\n") {
		prompt = strings.Join(strings.Fields(prompt), " ") // Windows 실행 파일 인자에 줄바꿈을 넣지 않는다
	}
	var argv []string
	switch s.Agent {
	case "claude":
		if !slices.Contains(claudePerm, s.Permission) {
			return nil, api.Errorf("bad_params", "bad permission mode")
		}
		argv = []string{"claude"}
		if s.Model != "" {
			argv = append(argv, "--model", s.Model)
		}
		if s.Effort != "" {
			argv = append(argv, "--effort", s.Effort)
		}
		if s.Permission != "" {
			argv = append(argv, "--permission-mode", s.Permission)
		}
	case "codex":
		argv = []string{"codex", "--no-daemon"}
		if s.Model != "" {
			argv = append(argv, "-m", s.Model)
		}
		if s.Effort != "" {
			if s.Effort == "max" {
				s.Effort = "xhigh"
			}
			argv = append(argv, "-c", `model_reasoning_effort="`+s.Effort+`"`)
		}
	case "shell":
		if prompt != "" {
			return nil, api.Errorf("bad_params", "a shell takes no first prompt")
		}
		if runtime.GOOS != "windows" {
			sh := os.Getenv("SHELL")
			if sh == "" {
				sh = "/bin/zsh"
			}
			return []string{sh, "-l"}, nil
		}
		return []string{"powershell.exe", "-NoLogo"}, nil
	default:
		return nil, api.Errorf("bad_params", "agent must be claude, codex or shell")
	}
	if prompt != "" {
		argv = append(argv, prompt)
	}
	return argv, nil
}

// cera가 띄운(라벨이 붙은) 살아 있는 터미널인지 확인한다. 사용자의 다른 터미널은 건드리지 않는다.
func (d *Daemon) ceraTerminal(ctx context.Context, hcc *hc.Client, address string, sessionOnly bool) (hc.Terminal, error) {
	t, err := hcc.Get(ctx, address)
	if err != nil {
		return t, err
	}
	if t.Labels["cera.project"] == "" || (sessionOnly && t.Labels["cera.session"] != "1") {
		return t, api.Errorf("forbidden", "terminal %s was not started by cera", address)
	}
	return t, nil
}

func (d *Daemon) sessionRoutes(s *api.Server) {
	// session.start {SessionSpec}: 프로젝트 폴더에서 에이전트·셸 터미널을 띄운다.
	s.Handle("session.start", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in SessionSpec
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		abs, _, err := d.project(in.Project)
		if err != nil {
			return nil, err
		}
		argv, err := sessionArgv(in)
		if err != nil {
			return nil, err
		}
		// 보여 줄 이름(한글 가능)은 라벨에, hc 이름은 영문 규칙(a-z 0-9 - _ .)에 맞춰 만든다.
		title := strings.TrimSpace(in.Name)
		if title == "" {
			title = in.Agent
			if in.Model != "" {
				title += " · " + in.Model
			}
		}
		if len([]rune(title)) > 40 {
			title = string([]rune(title)[:40])
		}
		name := hcName(in.Agent, title)
		hcc, err := (&hcRuntime{d: d}).client()
		if err != nil {
			return nil, api.Errorf("hc_unavailable", "%v", err)
		}
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		spec := hc.RunSpec{Argv: argv, Name: name, Cwd: abs, Labels: map[string]string{
			"cera.project": abs, "cera.session": "1", "cera.agent": in.Agent, "cera.title": title,
		}}
		// 앱 터미널 칸에 맞는 크기로 띄운다(기본 크기는 너무 커서 화면 아래만 보인다).
		spec.Size = &struct {
			Cols int `json:"cols"`
			Rows int `json:"rows"`
		}{Cols: 140, Rows: 36}
		t, err := hcc.Run(cctx, spec)
		if err != nil {
			return nil, err
		}
		return toWorker(t), nil
	})

	// session.stop {address}: 앱에서 띄운 세션 터미널을 끝내고 지운다.
	s.Handle("session.stop", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Address string `json:"address"`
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
		if _, err := d.ceraTerminal(cctx, hcc, in.Address, true); err != nil {
			return nil, err
		}
		if err := hcc.Kill(cctx, in.Address); err != nil && !hc.IsKind(err, "finished") && !hc.IsKind(err, "not_found") {
			return nil, err
		}
		// 프로그램이 끝날 때까지 잠깐 기다렸다가 지운다(살아 있으면 지울 수 없다).
		var rmErr error
		for i := 0; i < 20; i++ {
			if rmErr = hcc.Rm(cctx, in.Address); rmErr == nil || hc.IsKind(rmErr, "not_found") {
				return map[string]bool{"stopped": true}, nil
			}
			time.Sleep(150 * time.Millisecond)
		}
		return nil, rmErr
	})

	// terminal.keys {address, keys | answer}: cera가 띄운 터미널에 키를 보낸다(직접 입력, 세션의 예/아니오).
	s.Handle("terminal.keys", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Address string   `json:"address"`
			Keys    []string `json:"keys"`
			Answer  string   `json:"answer"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		if in.Answer != "" && in.Answer != "yes" && in.Answer != "no" {
			return nil, api.Errorf("bad_params", "answer must be yes or no")
		}
		if in.Answer == "" && (len(in.Keys) == 0 || len(in.Keys) > 64) {
			return nil, api.Errorf("bad_params", "keys must have 1..64 items")
		}
		hcc, err := (&hcRuntime{d: d}).client()
		if err != nil {
			return nil, api.Errorf("hc_unavailable", "%v", err)
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if _, err := d.ceraTerminal(cctx, hcc, in.Address, false); err != nil {
			return nil, err
		}
		keys := in.Keys
		if in.Answer != "" {
			screen, err := hcc.Read(cctx, in.Address, 0)
			if err != nil {
				return nil, err
			}
			keys = answerKeys(screenText(screen), in.Answer)
			if len(keys) == 0 {
				return nil, api.Errorf("no_choice", "화면에서 \"예\" 선택지를 찾지 못했습니다. 터미널에서 직접 골라 주세요(직접 입력을 켜고 방향키로 고른 뒤 Enter).")
			}
		}
		if err := hcc.Keys(cctx, in.Address, keys); err != nil {
			return nil, err
		}
		return map[string]any{"sent": true, "keys": keys}, nil
	})

	// folder.check {path}: 폴더를 열기 전에 상태를 본다(git 저장소인지, 첫 커밋이 있는지, 이미 등록됐는지).
	s.Handle("folder.check", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Path string `json:"path"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		abs, err := filepath.Abs(in.Path)
		if err != nil {
			return nil, err
		}
		if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
			return nil, api.Errorf("not_found", "folder not found: %s", abs)
		}
		_, cera := os.Stat(filepath.Join(abs, ".cera"))
		return map[string]any{"path": abs, "git": gitOK(ctx, abs, "rev-parse", "--is-inside-work-tree"),
			"commit": gitOK(ctx, abs, "rev-parse", "--verify", "HEAD"), "cera": cera == nil, "claude_trusted": claudeTrusted(abs)}, nil
	})

	// folder.git_init {path}: git 저장소를 만들고 빈 첫 커밋을 만든다(사용자 파일은 커밋하지 않는다).
	s.Handle("folder.git_init", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Path string `json:"path"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		abs, err := filepath.Abs(in.Path)
		if err != nil {
			return nil, err
		}
		if home, _ := os.UserHomeDir(); home != "" && sameProject(abs, home) {
			return nil, api.Errorf("bad_params", "the home folder cannot be a cera project: %s", abs)
		}
		if !gitOK(ctx, abs, "rev-parse", "--is-inside-work-tree") {
			if out, err := git(ctx, abs, "init"); err != nil {
				return nil, api.Errorf("git_failed", "git init: %v %s", err, out)
			}
		}
		if !gitOK(ctx, abs, "rev-parse", "--verify", "HEAD") {
			if out, err := git(ctx, abs, "commit", "--allow-empty", "-m", "cera: 시작"); err != nil {
				return nil, api.Errorf("git_failed", "first commit: %v %s", err, out)
			}
		}
		return map[string]bool{"git": true, "commit": true}, nil
	})
}

var nonName = regexp.MustCompile(`[^a-z0-9_.-]+`)

// hcName은 hc 터미널 이름이다: 영문 소문자·숫자로 줄이고, 겹치지 않게 짧은 무작위 꼬리를 붙인다.
func hcName(agent, title string) string {
	base := strings.Trim(nonName.ReplaceAllString(strings.ToLower(title), "-"), "-._")
	if base == "" {
		base = agent
	}
	if len(base) > 20 {
		base = strings.Trim(base[:20], "-._")
	}
	var b [3]byte
	_, _ = rand.Read(b[:])
	return "s-" + base + "-" + hex.EncodeToString(b[:])
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", append([]string{"-C", dir}, args...)...)
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func gitOK(ctx context.Context, dir string, args ...string) bool {
	_, err := git(ctx, dir, args...)
	return err == nil
}
