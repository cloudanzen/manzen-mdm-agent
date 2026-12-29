//go:build unix

package collector

import (
	"os/exec"
	"syscall"
)

// stopWithChildren gives the command a process group of its own, so that Cancel
// stops its children too, and nothing else.
func stopWithChildren(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
