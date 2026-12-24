package main

import (
	"os/exec"
	"syscall"
)

// detach는 데몬을 이 CLI와 분리된 프로세스로 띄운다(콘솔 창 없음, CLI가 끝나도 남음).
func detach(cmd *exec.Cmd) {
	const detached, newGroup, noWindow = 0x00000008, 0x00000200, 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: detached | newGroup | noWindow}
}
