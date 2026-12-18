//go:build !linux

package sandbox

import "os/exec"

func setProcGroup(cmd *exec.Cmd) {}
