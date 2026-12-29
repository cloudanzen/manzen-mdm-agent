//go:build !unix

package collector

import "os/exec"

func stopWithChildren(*exec.Cmd) {}
