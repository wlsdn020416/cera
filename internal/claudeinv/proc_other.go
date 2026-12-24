//go:build !windows

package claudeinv

import "os/exec"

func hide(*exec.Cmd) {}
