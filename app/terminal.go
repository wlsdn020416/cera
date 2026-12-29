package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"
	"time"
)

var terminalAddress = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.\-/]{0,63}$`)

// OpenTerminal은 진짜 터미널 창을 열어 hc 터미널에 붙인다(`hc attach`). 입력·크기·한글이 터미널 그대로 된다.
// 창을 닫으면 붙은 것만 떨어지고, 에이전트는 hc에서 계속 돈다.
//   - Windows: Windows Terminal의 "cera" 창에 탭으로(없으면 기본 콘솔 창)
//   - macOS: .command 파일을 여는 기본 앱(보통 터미널)의 새 창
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
	if err := checkTerminal(hcPath, address); err != nil {
		return err
	}
	return openWindow(title, hcPath, "attach", "--history", "3000", address)
}

// checkTerminal은 창을 열기 전에 붙을 수 있는 터미널인지 본다. 끝난 터미널에 붙으면 창이 떴다가 그대로 끝난다.
func checkTerminal(hcPath, address string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, hcPath, "get", "--json", address)
	hideWindow(cmd)
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return errors.New("hc가 5초 안에 답하지 않았습니다. Herdr 앱이 켜져 있는지 확인하세요")
	}
	return terminalState(stdout.Bytes(), stderr.Bytes(), err)
}

func terminalState(stdout, stderr []byte, err error) error {
	var out struct {
		State string `json:"state"`
		Error struct {
			Kind    string `json:"kind"`
			Message string `json:"message"`
		} `json:"error"`
	}
	for _, b := range [][]byte{stdout, stderr} {
		_ = json.Unmarshal(bytes.TrimSpace(b), &out)
	}
	switch {
	case out.Error.Kind == "not_found":
		return errors.New("이미 정리된 터미널입니다")
	case out.Error.Message != "":
		return errors.New("hc: " + out.Error.Message)
	case errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist):
		return errors.New("hc를 찾지 못했습니다. 상단의 [환경 점검]에서 설치하세요")
	case err != nil:
		return fmt.Errorf("hc: %w %s", err, bytes.TrimSpace(stderr))
	case out.State == "finished":
		return errors.New("이미 끝난 터미널입니다")
	}
	return nil
}

// openWindow는 터미널 창을 열어 명령을 실행한다. title에는 따옴표를 넣지 않는다.
func openWindow(title string, args ...string) error {
	switch goruntime.GOOS {
	case "windows":
		if wt, err := exec.LookPath("wt.exe"); err == nil {
			return launch(exec.Command(wt, append([]string{"-w", "cera", "new-tab", "--title", title, "--suppressApplicationTitle"}, args...)...))
		}
		return launch(exec.Command("cmd.exe", append([]string{"/c", "start", title}, args...)...))
	case "darwin":
		// AppleScript로 터미널을 조종하면 자동화 권한이 필요하고, 거절되면 창이 뜨지 않는다. 파일을 여는 데는 권한이 필요 없다.
		path, err := commandFile(title, args)
		if err != nil {
			return err
		}
		return launch(exec.Command("open", path))
	default:
		term, err := exec.LookPath("x-terminal-emulator")
		if err != nil {
			return errors.New("터미널 앱을 찾지 못했습니다. 터미널에서 직접 실행하세요: " + strings.Join(args, " "))
		}
		return launch(exec.Command(term, append([]string{"-T", title, "-e"}, args...)...))
	}
}

// launch는 창을 띄우는 명령을 실행하고, 바로 실패하면 그 이유를 돌려준다.
func launch(cmd *exec.Cmd) error {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("터미널 창을 열지 못했습니다: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
			return fmt.Errorf("터미널 창을 열지 못했습니다: %w %s", err, bytes.TrimSpace(stderr.Bytes()))
		}
	case <-time.After(3 * time.Second): // 창이 떠 있는 동안 끝나지 않는 터미널 앱도 있다
	}
	return nil
}

// commandFile은 한 번 실행하고 스스로 지워지는 스크립트를 만든다. 명령이 실패하면 이유를 읽을 수 있게 창을 잡아 둔다.
func commandFile(title string, args []string) (string, error) {
	f, err := os.CreateTemp("", "cera-*.command")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(commandScript(title, args))
	if err = errors.Join(err, f.Chmod(0o700), f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func commandScript(title string, args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = shellQuote(arg)
	}
	return `#!/bin/sh
rm -f "$0"
cd "$HOME"
clear
printf '\033]0;%s\007' ` + shellQuote(title) + `
` + strings.Join(quoted, " ") + `
code=$?
if [ "$code" -ne 0 ]; then
	printf '\n연결이 끝났습니다(코드 %s). Enter를 누르면 닫습니다. ' "$code"
	read -r _
fi
exit "$code"
`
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
