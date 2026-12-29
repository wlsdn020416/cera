package quota

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	sendEvery   = 15 * time.Second
	sendTimeout = 400 * time.Millisecond
	// nested는 사용자의 원래 명령이 다시 cera statusline을 부를 때 끝없이 도는 것을 막는다.
	nested = "CERA_STATUSLINE"
)

// StatusLine은 Cera 작업자의 --settings에 넣을 statusLine이다. 사용자의 원래 설정(padding 등)을 지키고 command만 바꾼다.
// 원래 명령은 부를 때 설정 파일에서 다시 읽는다. 실행 명령이나 기록에 사용자의 명령을 남기지 않기 위해서다.
func StatusLine(exe, claudeHome, root, worktree string) map[string]any {
	if exe == "" {
		return nil
	}
	line := map[string]any{}
	maps.Copy(line, original(claudeHome, root, worktree))
	line["type"] = "command"
	line["command"] = shellExe(exe, runtime.GOOS) + " statusline --root=" + encodePath(root) + " --worktree=" + encodePath(worktree)
	return line
}

// 경로는 셸(sh, Git Bash, PowerShell)마다 따옴표 규칙이 달라 base64url로 넘긴다.
func encodePath(p string) string { return base64.RawURLEncoding.EncodeToString([]byte(p)) }

func decodePath(s string) string {
	b, _ := base64.RawURLEncoding.DecodeString(s)
	return string(b)
}

// shellExe는 셸에 쓸 cera 이름이다. Windows에서는 Git Bash와 PowerShell 어느 쪽이 부를지 몰라 따옴표를 쓸 수 없다.
func shellExe(exe, goos string) string {
	if goos != "windows" {
		return "'" + strings.ReplaceAll(exe, "'", `'\''`) + "'"
	}
	p := strings.ReplaceAll(exe, `\`, "/")
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/:._-", r)
	}
	if strings.IndexFunc(p, func(r rune) bool { return !plain(r) }) < 0 {
		return p
	}
	return "cera" // 작업자 PATH의 맨 앞이 cera 폴더다
}

// original은 사용자의 원래 statusLine 설정이다. Claude와 같은 순서(프로젝트 개인, 프로젝트 공유, 사용자)로 찾는다. 없으면 nil이다.
func original(claudeHome, root, worktree string) map[string]any {
	var files []string
	if root != "" {
		files = append(files, filepath.Join(root, ".claude", "settings.local.json")) // worktree에서도 원래 폴더의 것을 쓴다
	}
	if shared := cmp.Or(worktree, root); shared != "" {
		files = append(files, filepath.Join(shared, ".claude", "settings.json"))
	}
	files = append(files, filepath.Join(claudeHome, "settings.json"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var set struct {
			Line map[string]any `json:"statusLine"`
		}
		if json.Unmarshal(b, &set) != nil || set.Line == nil {
			continue
		}
		if c, _ := set.Line["command"].(string); set.Line["type"] != "command" || strings.TrimSpace(c) == "" {
			return nil
		}
		return set.Line
	}
	return nil
}

// StatusLineRun은 cera statusline 한 번의 실행이다.
type StatusLineRun struct {
	Args       []string
	In         io.Reader
	Out, Err   io.Writer
	ClaudeHome string
	Dir        string // 작업자마다 마지막 전송 시각을 적어 둘 폴더
	Send       func(ctx context.Context, usage []Usage) error
	Now        func() time.Time
}

// Run은 사용자의 원래 명령을 같은 입력으로 실행해 출력을 그대로 내보내고, 그동안 한도만 데몬에 보낸다.
// 돌려주는 값은 원래 명령의 종료 코드다. 전송 실패는 어디에도 드러나지 않는다.
func (r StatusLineRun) Run(ctx context.Context) int {
	fs := flag.NewFlagSet("statusline", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	root64, worktree64 := fs.String("root", "", ""), fs.String("worktree", "", "")
	_ = fs.Parse(r.Args)
	root, worktree := decodePath(*root64), decodePath(*worktree64)
	input, err := io.ReadAll(r.In)
	if err != nil || os.Getenv(nested) != "" {
		return 0
	}
	if r.Now == nil {
		r.Now = time.Now
	}
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		r.send(ctx, root+"\x00"+worktree, input)
	}()
	code := 0
	if line := original(r.ClaudeHome, root, worktree); line != nil {
		code = r.runOriginal(ctx, line["command"].(string), input)
	}
	<-sent // sendTimeout 안에 끝난다
	return code
}

func (r StatusLineRun) runOriginal(ctx context.Context, command string, input []byte) int {
	name, args := shell(command)
	cmd := exec.CommandContext(ctx, name, args...)
	hideWindow(cmd)
	cmd.Env = append(os.Environ(), nested+"=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(string(input)), r.Out, r.Err
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() > 0:
		return exit.ExitCode()
	case cmd.ProcessState != nil && cmd.ProcessState.Success():
		return 0 // 입력을 다 읽지 않고 끝난 명령도 성공이다
	case err != nil:
		return 1
	}
	return 0
}

// shell은 Claude Code와 같은 셸을 고른다: Windows는 Git Bash, 없으면 PowerShell.
func shell(command string) (string, []string) {
	if runtime.GOOS != "windows" {
		return "/bin/sh", []string{"-c", command}
	}
	paths := []string{os.Getenv("CLAUDE_CODE_GIT_BASH_PATH")}
	if git, err := exec.LookPath("git"); err == nil {
		paths = append(paths, filepath.Join(filepath.Dir(filepath.Dir(git)), "bin", "bash.exe"))
	}
	paths = append(paths, filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe"))
	for _, p := range paths {
		if fi, err := os.Stat(p); p != "" && err == nil && !fi.IsDir() {
			return p, []string{"-c", command}
		}
	}
	return "powershell", []string{"-NoProfile", "-Command", command}
}

// send는 작업자마다 15초에 한 번만 보낸다. 전송 시각은 보내기 전에 적어 실패해도 곧바로 다시 하지 않는다.
// 새 API 응답이 없었으면 보내지 않는다. 쉬는 작업자의 지난 값이 다른 작업자의 새 값을 덮지 않게 한다.
func (r StatusLineRun) send(ctx context.Context, worker string, input []byte) {
	usage := ParseStatusLine(input)
	if len(usage) == 0 || r.Send == nil {
		return
	}
	mark := responseMark(input)
	id := sha256.Sum256([]byte(worker))
	stamp := filepath.Join(r.Dir, hex.EncodeToString(id[:12]))
	now := r.Now()
	last := ""
	if fi, err := os.Stat(stamp); err == nil {
		if since := now.Sub(fi.ModTime()); since >= 0 && since < sendEvery {
			return
		}
		b, _ := os.ReadFile(stamp)
		last = string(b)
	}
	if mark != "" && mark == last {
		return
	}
	if os.MkdirAll(r.Dir, 0o755) != nil || os.WriteFile(stamp, []byte(last), 0o600) != nil || os.Chtimes(stamp, now, now) != nil {
		return // 간격을 지킬 수 없으면 보내지 않는다
	}
	r.sweep(now)
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Send(ctx, usage) }()
	select {
	case err := <-done:
		if err == nil && os.WriteFile(stamp, []byte(mark), 0o600) == nil {
			_ = os.Chtimes(stamp, now, now)
		}
	case <-ctx.Done():
	}
}

// responseMark는 API 응답이 새로 있었는지 가리는 해시다. 응답이 올 때마다 느는 값이 없으면 ""이다.
func responseMark(input []byte) string {
	var in struct {
		Cost struct {
			API *float64 `json:"total_api_duration_ms"`
		} `json:"cost"`
	}
	if json.Unmarshal(input, &in) != nil || in.Cost.API == nil {
		return ""
	}
	sum := sha256.Sum256(strconv.AppendFloat(nil, *in.Cost.API, 'g', -1, 64))
	return hex.EncodeToString(sum[:12])
}

// sweep은 하루 넘게 쓰지 않은 표시 파일을 지운다.
func (r StatusLineRun) sweep(now time.Time) {
	files, _ := os.ReadDir(r.Dir)
	for _, f := range files {
		if fi, err := f.Info(); err == nil && fi.Mode().IsRegular() && now.Sub(fi.ModTime()) > 24*time.Hour {
			_ = os.Remove(filepath.Join(r.Dir, f.Name()))
		}
	}
}
