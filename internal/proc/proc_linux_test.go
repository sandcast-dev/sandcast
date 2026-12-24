package proc

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// helperEnv makes the test binary act as a sandcast that runs one long
// command and prints its process id.
const helperEnv = "SANDCAST_PROC_TEST_HELPER"

func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "1" {
		cmd := Command(context.Background(), Grace, "/bin/sh", "-c", `echo $$; while :; do sleep 0.1; done`)
		cmd.Stdout = os.Stdout
		fmt.Fprintln(os.Stderr, Run(cmd))
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// ended reports whether process pid is gone or a zombie that nobody reaps,
// as in a container whose first process is this test.
func ended(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return true
	}
	_, rest, _ := strings.Cut(string(data), ") ")
	return strings.HasPrefix(rest, "Z") || strings.HasPrefix(rest, "X")
}

// TestChildEndsWithAKilledParent covers FR-012 and SC-005: a parent killed
// with SIGKILL cannot stop its command, so the kernel does.
func TestChildEndsWithAKilledParent(t *testing.T) {
	parent := exec.Command(os.Args[0])
	parent.Env = append(os.Environ(), helperEnv+"=1")
	stdout, err := parent.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, parent.Start())
	line, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	child, err := strconv.Atoi(strings.TrimSpace(line))
	require.NoError(t, err)
	require.False(t, ended(child), "the command runs")

	require.NoError(t, parent.Process.Signal(syscall.SIGKILL))
	_ = parent.Wait()
	assert.Eventually(t, func() bool { return ended(child) }, 10*time.Second, 20*time.Millisecond, "the command ends with its parent")
}

// TestChildSurvivesEndingThreads checks the second half of FR-012: the
// kernel sends the parent death signal when the thread that started the
// command ends, so a command must not depend on a thread Go may end.
func TestChildSurvivesEndingThreads(t *testing.T) {
	stop := make(chan struct{})
	var churn sync.WaitGroup
	for range 8 {
		churn.Add(1)
		go func() {
			defer churn.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				done := make(chan struct{})
				go func() {
					// A goroutine that ends while it is locked ends its thread.
					runtime.LockOSThread()
					close(done)
				}()
				<-done
			}
		}()
	}
	var runs sync.WaitGroup
	errs := make([]error, 20)
	for i := range errs {
		runs.Add(1)
		go func() {
			defer runs.Done()
			errs[i] = Run(Command(context.Background(), Grace, "/bin/sh", "-c", "sleep 1"))
		}()
	}
	runs.Wait()
	close(stop)
	churn.Wait()
	for i, err := range errs {
		assert.NoError(t, err, "command %d", i)
	}
}
