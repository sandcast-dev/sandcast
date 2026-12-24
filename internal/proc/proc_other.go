//go:build !linux

package proc

import "os/exec"

func run(cmd *exec.Cmd) error { return cmd.Run() }
