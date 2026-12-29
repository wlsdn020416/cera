package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
)

func TestTerminalState(t *testing.T) {
	for _, tc := range []struct {
		out, errOut string
		err         error
		want        string // 빈 값이면 붙을 수 있다
	}{
		{out: `{"state":"live"}`},
		{out: `{"state":"finished"}`, want: "이미 끝난"},
		{errOut: `{"error":{"kind":"not_found","message":"no terminal"}}`, err: errors.New("exit status 3"), want: "이미 정리된"},
		{out: `{"error":{"kind":"unavailable","message":"no server"}}`, err: errors.New("exit status 1"), want: "no server"},
		{errOut: "boom", err: errors.New("exit status 1"), want: "boom"},
		{err: &exec.Error{Name: "hc", Err: exec.ErrNotFound}, want: "환경 점검"},
	} {
		err := terminalState([]byte(tc.out), []byte(tc.errOut), tc.err)
		if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}

func TestLaunchReportsFailure(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("sh가 필요하다")
	}
	if err := launch(exec.Command("sh", "-c", "echo 거절 >&2; exit 1")); err == nil || !strings.Contains(err.Error(), "거절") {
		t.Fatal(err)
	}
	if err := launch(exec.Command("true")); err != nil {
		t.Fatal(err)
	}
}

func TestCommandFile(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("sh가 필요하다")
	}
	t.Setenv("TMPDIR", t.TempDir())
	out := filepath.Join(t.TempDir(), "it's 결과")
	path, err := commandFile("제목 100%s", []string{"sh", "-c", `printf '%s' "$1" > "$2"; exit 7`, "x", `a'b "c" $HOME`, out})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path)
	cmd.Stdin = strings.NewReader("\n")
	text, err := cmd.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 || !strings.Contains(string(text), "코드 7") || !strings.Contains(string(text), "제목 100%s") {
		t.Fatalf("%v %q", err, text)
	}
	if b, _ := os.ReadFile(out); string(b) != `a'b "c" $HOME` {
		t.Fatalf("%q", b)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("스크립트가 남았다")
	}
}
