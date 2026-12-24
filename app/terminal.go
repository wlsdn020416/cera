package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"
)

var terminalAddress = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.\-/]{0,63}$`)

// OpenTerminal은 진짜 터미널 창을 열어 hc 터미널에 붙인다(`hc attach`). 입력·크기·한글이 터미널 그대로 된다.
// 창을 닫으면 붙은 것만 떨어지고, 에이전트는 hc에서 계속 돈다.
//   - Windows: Windows Terminal의 "cera" 창에 탭으로(없으면 기본 콘솔 창)
//   - macOS: 터미널 앱의 새 창
//   - 그 밖: x-terminal-emulator
func (a *App) OpenTerminal(address, title string) error {
	if !terminalAddress.MatchString(address) {
		return errors.New("터미널 주소가 올바르지 않습니다: " + address)
	}
	hcPath := hcExecutable()
	title = strings.Map(func(r rune) rune {
		if r == ';' || r == '"' || r == '\'' || r == '\\' || r < ' ' {
			return ' '
		}
		return r
	}, title)
	if title = strings.TrimSpace(title); title == "" {
		title = address
	}
	args := []string{"attach", "--history", "3000", address}
	switch goruntime.GOOS {
	case "windows":
		if wt, err := exec.LookPath("wt.exe"); err == nil {
			return exec.Command(wt, append([]string{"-w", "cera", "new-tab", "--title", title, "--suppressApplicationTitle", hcPath}, args...)...).Start()
		}
		return exec.Command("cmd.exe", append([]string{"/c", "start", title, hcPath}, args...)...).Start()
	case "darwin":
		// 주소는 위에서 검사했고 경로는 따옴표로 감싸므로 AppleScript 문자열에 그대로 넣어도 안전하다.
		line := shellQuote(hcPath) + " " + strings.Join(args, " ")
		script := `tell application "Terminal"
	activate
	do script "` + strings.ReplaceAll(line, `"`, `\"`) + `"
end tell`
		return exec.Command("osascript", "-e", script).Start()
	default:
		term, err := exec.LookPath("x-terminal-emulator")
		if err != nil {
			return errors.New("터미널 앱을 찾지 못했습니다. 터미널에서 hc attach " + address + " 를 실행하세요")
		}
		return exec.Command(term, append([]string{"-T", title, "-e", hcPath}, args...)...).Start()
	}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func hcExecutable() string {
	if p, err := exec.LookPath("hc"); err == nil {
		return p
	}
	var candidates []string
	if goruntime.GOOS == "windows" {
		candidates = append(candidates, filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "herdr-core", "hc.exe"))
	} else if home, err := os.UserHomeDir(); err == nil {
		// 앱은 로그인 셸의 PATH를 받지 못하므로 흔한 설치 위치를 직접 본다.
		candidates = append(candidates, filepath.Join(home, ".local", "bin", "hc"), "/opt/homebrew/bin/hc", "/usr/local/bin/hc")
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "hc"
}
