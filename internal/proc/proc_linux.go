package proc

import (
	"os/exec"
	"runtime"
	"syscall"
)

// run sets the parent death signal. The kernel sends it when the thread that
// created the command ends, not only when the process does, and Go may end a
// thread at any time (https://go.dev/issue/27505). The goroutine therefore
// keeps its thread until the command has ended. A sandcast that dies between
// the fork and the setting of the signal is covered by the fork code of Go,
// which compares the parent process and signals the command itself.
func run(cmd *exec.Cmd) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGTERM
	return cmd.Run()
}
