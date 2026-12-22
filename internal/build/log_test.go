package build

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openTestLog(t *testing.T, dir string, progress io.Writer) *Log {
	t.Helper()
	l, err := OpenLog(dir, ".sandcast/build/openshell", progress)
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func readLog(t *testing.T, l *Log) string {
	t.Helper()
	data, err := os.ReadFile(l.Path())
	require.NoError(t, err)
	return string(data)
}

func TestLogMarkers(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, BuildLogName), []byte("### sandcast done: succeeded\n"), 0o644))
	var progress strings.Builder
	l := openTestLog(t, dir, &progress)
	assert.Empty(t, readLog(t, l), "an earlier log is gone at once")

	l.DirPhase(PhaseContext)
	l.Phase(PhasePass1, "demo:stage")
	_, err := l.Write([]byte("STEP 1\nno line end"))
	require.NoError(t, err)
	l.Phase(PhaseResolve, "demo:stage")
	l.Phase(PhasePass2, "demo:latest")
	l.DirPhase(PhaseOutputs)
	l.Phase(PhaseVerify, "demo:latest")
	l.Phase(PhasePush, "demo:latest")
	l.Finish(context.Background(), nil)
	l.Finish(context.Background(), errors.New("late"))
	want := `### sandcast scan context: .sandcast/build/openshell
### sandcast pass 1: demo:stage
STEP 1
no line end
### sandcast resolve: demo:stage
### sandcast pass 2: demo:latest
### sandcast scan outputs: .sandcast/build/openshell
### sandcast verify: demo:latest
### sandcast push: demo:latest
### sandcast done: succeeded
`
	assert.Equal(t, want, readLog(t, l), "one outcome line, every marker on a line of its own")
	assert.Equal(t, want, progress.String())
}

func TestLogOutcome(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, phase := range []Phase{PhaseContext, PhasePass1, PhaseResolve, PhasePass2, PhaseOutputs, PhaseVerify, PhasePush} {
		for _, tt := range []struct {
			ctx  context.Context
			err  error
			want string
		}{
			{context.Background(), errors.New("token hunter2 rejected"), "failed in " + string(phase)},
			{cancelled, errors.New("signal: terminated"), "interrupted in " + string(phase)},
			{cancelled, nil, "succeeded"},
		} {
			l := openTestLog(t, t.TempDir(), nil)
			l.Phase(phase, "x")
			l.Finish(tt.ctx, tt.err)
			assert.Equal(t, "### sandcast "+string(phase)+": x\n### sandcast done: "+tt.want+"\n", readLog(t, l), "no error text")
		}
	}
}

func TestLogProgressErrorIsNoLogError(t *testing.T) {
	l := openTestLog(t, t.TempDir(), errWriter{})
	n, err := l.Write([]byte("line\n"))
	require.NoError(t, err)
	assert.Equal(t, 5, n)
	assert.Equal(t, "line\n", readLog(t, l))
}

type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

// A committed symlink at build.log must not make sandcast truncate the link
// target and stream the engine output into it.
func TestOpenLogRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "bashrc")
	require.NoError(t, os.WriteFile(victim, []byte("keep\n"), 0o644))
	require.NoError(t, os.Symlink(victim, filepath.Join(dir, BuildLogName)))
	_, err := OpenLog(dir, "x", nil)
	require.ErrorContains(t, err, BuildLogName+" is a symlink")
	data, err := os.ReadFile(victim)
	require.NoError(t, err)
	assert.Equal(t, "keep\n", string(data), "the link target is neither truncated nor written")

	// A dangling link must not create its target either.
	missing := filepath.Join(t.TempDir(), "created")
	require.NoError(t, os.Remove(filepath.Join(dir, BuildLogName)))
	require.NoError(t, os.Symlink(missing, filepath.Join(dir, BuildLogName)))
	_, err = OpenLog(dir, "x", nil)
	require.ErrorContains(t, err, BuildLogName+" is a symlink")
	assert.NoFileExists(t, missing)
}
