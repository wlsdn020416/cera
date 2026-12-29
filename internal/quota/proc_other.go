//go:build !windows

package quota

import (
	"os/exec"
	"syscall"
)

// procTree는 띄운 프로세스와 그 자식이다. npm으로 설치한 codex는 실제 프로그램을 자식으로 띄운다.
type procTree struct{ pgid int }

func startTree(cmd *exec.Cmd) (*procTree, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &procTree{pgid: cmd.Process.Pid}, nil
}

func (t *procTree) kill() { _ = syscall.Kill(-t.pgid, syscall.SIGKILL) }

func (t *procTree) close() {}

func hideWindow(*exec.Cmd) {}
