//go:build !windows

package skillshare

import "os/exec"

func hideWindow(*exec.Cmd) {}
