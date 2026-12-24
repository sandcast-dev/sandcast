package build

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Phase is a phase of a build that runs under the build lock.
type Phase string

// The phases in the order they run. PhaseVerify and PhasePush run on
// request only.
const (
	PhaseContext Phase = "scan context"
	PhasePass1   Phase = "pass 1"
	PhaseResolve Phase = "resolve"
	PhasePass2   Phase = "pass 2"
	PhaseOutputs Phase = "scan outputs"
	PhaseVerify  Phase = "verify"
	PhasePush    Phase = "push"
)

// markerPrefix starts every line sandcast writes about the progress of a
// build (contracts/build-log.md of spec 004).
const markerPrefix = "### sandcast "

// Log is build.log: the phase markers and the output of the engine. The
// markers serve progress and diagnosis only, because a command inside the
// image can print the same text; the result of a build is its exit status
// and its report.
type Log struct {
	file *os.File
	// out is file, except in tests that make writing fail.
	out  io.Writer
	path string
	// name is the build directory as the markers show it.
	name     string
	progress io.Writer
	phase    Phase
	// midLine is true when the last output did not end its line.
	midLine  bool
	finished bool
}

// OpenLog starts build.log in dir anew. The caller holds the build lock of
// dir. name is how the markers call dir. progress, which may be nil, gets
// everything the log gets; its errors are ignored. The file is truncated in
// place, so a symlink there is refused rather than followed: the output must
// never land outside dir.
func OpenLog(dir, name string, progress io.Writer) (*Log, error) {
	path := filepath.Join(dir, BuildLogName)
	f, err := openNoFollow(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, fmt.Errorf("create build log: %w", err)
	}
	return &Log{file: f, out: f, path: path, name: name, progress: progress}, nil
}

// Path returns the path of the log file.
func (l *Log) Path() string { return l.path }

// Write implements io.Writer. It returns the error of the log file only.
func (l *Log) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if l.progress != nil {
		_, _ = l.progress.Write(p)
	}
	l.midLine = p[len(p)-1] != '\n'
	return l.out.Write(p)
}

// DirPhase is Phase for a phase that works on the build directory.
func (l *Log) DirPhase(p Phase) { l.Phase(p, l.name) }

// Phase writes the marker of the phase that starts now. detail names what
// the phase works on.
func (l *Log) Phase(p Phase, detail string) {
	l.phase = p
	l.marker(string(p) + ": " + detail)
}

// Finish writes the outcome of the build, once: err nil means it succeeded,
// otherwise it was interrupted when ctx is cancelled and failed when not.
// The line names the last phase and never contains the text of err.
func (l *Log) Finish(ctx context.Context, err error) {
	if l.finished {
		return
	}
	l.finished = true
	switch {
	case err == nil:
		l.marker("done: succeeded")
	case ctx.Err() != nil:
		l.marker("done: interrupted in " + string(l.phase))
	default:
		l.marker("done: failed in " + string(l.phase))
	}
}

// Close closes the log file.
func (l *Log) Close() error { return l.file.Close() }

// marker writes one marker on a line of its own. A failed write is ignored:
// the engine output that follows reports it.
func (l *Log) marker(text string) {
	line := markerPrefix + text + "\n"
	if l.midLine {
		line = "\n" + line
	}
	_, _ = io.WriteString(l, line)
}
