package daemon

import (
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestSessionArgv(t *testing.T) {
	shell := "powershell.exe -NoLogo"
	if runtime.GOOS != "windows" {
		t.Setenv("SHELL", "/bin/sh")
		shell = "/bin/sh -l"
	}
	cases := []struct {
		in   SessionSpec
		want string
	}{
		{SessionSpec{Agent: "claude"}, "claude"},
		{SessionSpec{Agent: "claude", Model: "opus", Effort: "high", Permission: "auto", Prompt: "안녕\n하세요"}, "claude --model opus --effort high --permission-mode auto 안녕 하세요"},
		{SessionSpec{Agent: "codex", Model: "gpt-5.5", Effort: "max"}, `codex --no-daemon -m gpt-5.5 -c model_reasoning_effort="xhigh"`},
		{SessionSpec{Agent: "shell"}, shell},
	}
	for _, c := range cases {
		got, err := sessionArgv(c.in)
		if err != nil || strings.Join(got, " ") != c.want {
			t.Fatalf("%+v: %q %v", c.in, got, err)
		}
	}
	for _, bad := range []SessionSpec{{Agent: "rm"}, {Agent: "claude", Model: "x; rm"}, {Agent: "claude", Permission: "bypassPermissions"}, {Agent: "shell", Prompt: "x"}} {
		if _, err := sessionArgv(bad); err == nil {
			t.Fatalf("%+v should fail", bad)
		}
	}
}

func TestHCName(t *testing.T) {
	valid := regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,31}$`)
	for _, title := range []string{"시험 셸", "claude · opus", "Refactor THE thing please now ok", ""} {
		n := hcName("claude", title)
		if !valid.MatchString(n) {
			t.Fatalf("%q → %q", title, n)
		}
	}
}
