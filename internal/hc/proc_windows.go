package hc

import (
	"os/exec"
	"syscall"
)

// hideWindow는 Windows에서 hc connect가 콘솔 창을 띄우지 않게 한다.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
