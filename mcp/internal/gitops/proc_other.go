//go:build !unix

package gitops

import "os/exec"

func configureProcess(cmd *exec.Cmd) {}

func reapGroup(cmd *exec.Cmd) {}
