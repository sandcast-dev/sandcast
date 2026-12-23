// Package proc starts the host commands of sandcast: the container engine,
// mise, openshell, git and version queries. Every command stops the same
// way when its context is cancelled, and on Linux it gets a termination
// signal when sandcast dies.
package proc

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
	"time"
)

const (
	// Grace is how long the engine, mise and openshell may take to stop, so
	// podman can remove its build containers and openshell can finish a
	// request.
	Grace = 15 * time.Second
	// GraceShort is the same for short queries such as git and tool
	// versions.
	GraceShort = 2 * time.Second
)

// Command returns a command that a cancelled ctx stops with SIGTERM and,
// after grace, with SIGKILL. The caller sets its environment, directory and
// streams and runs it with Run.
func Command(ctx context.Context, grace time.Duration, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = grace
	return cmd
}

// Run runs cmd and waits for it, like cmd.Run. On Linux the command gets
// SIGTERM when sandcast dies for any reason, also by SIGKILL. macOS has no
// such mechanism.
//
// A command that succeeded but left a process behind that keeps its output
// open is a success. os/exec reports exec.ErrWaitDelay then, after it has
// waited cmd.WaitDelay for the output.
func Run(cmd *exec.Cmd) error {
	if err := run(cmd); !errors.Is(err, exec.ErrWaitDelay) {
		return err
	}
	return nil
}
