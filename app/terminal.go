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
// 창을 닫으면 붙은 것만 떨어지고, 에이전트는 hc에서 계속 돈다. Cera가 연 터미널은 Windows Terminal의
// "cera" 창에 탭으로 모인다. Windows Terminal이 없으면 기본 콘솔 창을 연다.
func (a *App) OpenTerminal(address, title string) error {
	if !terminalAddress.MatchString(address) {
		return errors.New("터미널 주소가 올바르지 않습니다: " + address)
	}
	if goruntime.GOOS != "windows" {
		return errors.New("터미널 창 열기는 아직 Windows만 지원합니다. 터미널에서 hc attach " + address + " 를 실행하세요")
	}
	hcPath := hcExecutable()
	title = strings.Map(func(r rune) rune {
		if r == ';' || r == '"' || r < ' ' {
			return ' '
		}
		return r
	}, title)
	if title = strings.TrimSpace(title); title == "" {
		title = address
	}
	args := []string{"attach", "--history", "3000", address}
	if wt, err := exec.LookPath("wt.exe"); err == nil {
		cmd := exec.Command(wt, append([]string{"-w", "cera", "new-tab", "--title", title, "--suppressApplicationTitle", hcPath}, args...)...)
		return cmd.Start()
	}
	cmd := exec.Command("cmd.exe", append([]string{"/c", "start", title, hcPath}, args...)...)
	return cmd.Start()
}

func hcExecutable() string {
	if p, err := exec.LookPath("hc"); err == nil {
		return p
	}
	p := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "herdr-core", "hc.exe")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return "hc"
}
