//go:build !windows

package envsetup

import (
	"os/exec"
	"syscall"
)

func hideWindow(*exec.Cmd) {}

// detach는 대화형 셸이 Cera를 띄운 터미널을 건드리지 않게 새 세션에서 실행한다.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
