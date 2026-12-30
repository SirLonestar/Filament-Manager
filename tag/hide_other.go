//go:build !windows

package tag

import "os/exec"

func hideWindow(*exec.Cmd) {}
