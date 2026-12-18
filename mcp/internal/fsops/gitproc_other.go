//go:build !unix

package fsops

import "os/exec"

func configureProcess(cmd *exec.Cmd) {}

func reapGroup(cmd *exec.Cmd) {}
