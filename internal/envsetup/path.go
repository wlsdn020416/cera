package envsetup

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

const pathMark = "__CERA_PATH__"

// FixPath는 Finder나 Dock에서 켰을 때 빠지는 PATH를 채운다. 이런 앱은 셸 설정을 읽지 않아서
// 설치된 hc, claude, codex도 찾지 못한다. 원래 있던 경로의 순서는 바꾸지 않고 뒤에 더한다.
func FixPath() {
	if runtime.GOOS == "windows" || os.Getenv("CERA_PATH_FIXED") != "" {
		return
	}
	home, _ := os.UserHomeDir()
	path := mergePath(os.Getenv("PATH"),
		filepath.Join(home, ".local", "bin"), filepath.Join(home, ".opencode", "bin"), "/opt/homebrew/bin", "/usr/local/bin")
	_ = os.Setenv("PATH", path)
	// nvm처럼 셸 설정에서만 잡히는 경로는 로그인 셸에 물어본다. 터미널에서 켰으면 이미 PATH에 있다.
	if os.Getenv("TERM") == "" && !allFound("hc", "claude", "codex") {
		if p := shellPath(); p != "" {
			_ = os.Setenv("PATH", mergePath(path, filepath.SplitList(p)...))
		}
	}
	_ = os.Setenv("CERA_PATH_FIXED", "1") // 앱이 띄우는 데몬은 이 PATH를 그대로 물려받는다
}

func allFound(names ...string) bool {
	return !slices.ContainsFunc(names, func(n string) bool { _, err := exec.LookPath(n); return err != nil })
}

func mergePath(path string, extra ...string) string {
	list := filepath.SplitList(path)
	for _, dir := range extra {
		if filepath.IsAbs(dir) && !slices.Contains(list, dir) {
			list = append(list, dir)
		}
	}
	return strings.Join(list, string(os.PathListSeparator))
}

func shellPath() string {
	sh := os.Getenv("SHELL")
	if !filepath.IsAbs(sh) {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh, "-ilc", `printf '\n`+pathMark+`%s\n' "$(printenv PATH)"`)
	cmd.WaitDelay = 200 * time.Millisecond
	detach(cmd)
	out, _ := cmd.Output()
	return markedPath(string(out))
}

// markedPath는 셸 시작 문구에 섞인 출력에서 PATH 줄만 꺼낸다.
func markedPath(out string) string {
	for line := range strings.Lines(out) {
		if p, ok := strings.CutPrefix(strings.TrimSpace(line), pathMark); ok {
			return p
		}
	}
	return ""
}
