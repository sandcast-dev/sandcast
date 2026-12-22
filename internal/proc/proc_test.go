package proc

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readyWriter closes ready when the first output arrives.
type readyWriter struct {
	buf   bytes.Buffer
	ready chan struct{}
}

func (w *readyWriter) Write(p []byte) (int, error) {
	if w.buf.Len() == 0 {
		close(w.ready)
	}
	return w.buf.Write(p)
}

// runCancelled runs script in sh, cancels it after its first output and
// returns the output, the time from the cancellation on and the error.
func runCancelled(t *testing.T, grace time.Duration, script string) (string, time.Duration, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &readyWriter{ready: make(chan struct{})}
	cmd := Command(ctx, grace, "/bin/sh", "-c", script)
	cmd.Stdout = out
	done := make(chan error, 1)
	go func() { done <- Run(cmd) }()
	select {
	case <-out.ready:
	case err := <-done:
		t.Fatalf("the script ended early: %v", err)
	}
	start := time.Now()
	cancel()
	err := <-done
	return out.buf.String(), time.Since(start), err
}

func TestCancelSendsSIGTERMFirst(t *testing.T) {
	out, took, err := runCancelled(t, 10*time.Second, `trap 'echo stopped; exit 7' TERM; echo ready; while :; do sleep 0.05; done`)
	var ee *exec.ExitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, 7, ee.ExitCode(), "the command ended by itself")
	assert.Equal(t, "ready\nstopped\n", out)
	assert.Less(t, took, 8*time.Second, "it was not killed after the grace period")
}

func TestCancelKillsAfterTheGracePeriod(t *testing.T) {
	_, took, err := runCancelled(t, 300*time.Millisecond, `trap '' TERM; echo ready; while :; do sleep 0.05; done`)
	var ee *exec.ExitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, -1, ee.ExitCode(), "ended by a signal")
	assert.GreaterOrEqual(t, took, 300*time.Millisecond)
	assert.Less(t, took, 10*time.Second)
}

func TestRunKeepsOutputAndErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	cmd := Command(context.Background(), GraceShort, "/bin/sh", "-c", "echo out; echo err >&2; exit 3")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := Run(cmd)
	var ee *exec.ExitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, 3, ee.ExitCode())
	assert.Equal(t, "out\n", stdout.String())
	assert.Equal(t, "err\n", stderr.String())

	assert.ErrorIs(t, Run(Command(context.Background(), GraceShort, "sandcast-no-such-command")), exec.ErrNotFound)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	assert.ErrorIs(t, Run(Command(ctx, GraceShort, "/bin/sh", "-c", "exit 0")), context.Canceled, "nothing starts under a cancelled context")
}

// A command that succeeded is a success, also when a process it left behind
// still holds the output open.
func TestRunIgnoresAProcessLeftBehind(t *testing.T) {
	var out bytes.Buffer
	cmd := Command(context.Background(), 300*time.Millisecond, "/bin/sh", "-c", "sleep 5 & echo done")
	cmd.Stdout = &out
	start := time.Now()
	require.NoError(t, Run(cmd))
	assert.Equal(t, "done\n", out.String())
	assert.Less(t, time.Since(start), 4*time.Second)
}

// TestOnlyProcStartsCommands keeps every host command on the one path that
// stops it properly (FR-011, FR-012).
func TestOnlyProcStartsCommands(t *testing.T) {
	root, err := filepath.Abs("../..")
	require.NoError(t, err)
	forbidden := map[string][]string{
		"os/exec": {"Command", "CommandContext"},
		"os":      {"StartProcess"},
		"syscall": {"ForkExec", "StartProcess", "Exec"},
	}
	files := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if rel != "." && strings.HasPrefix(d.Name(), ".") || rel == filepath.Join("internal", "proc") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		files++
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		banned := map[string][]string{}
		usesProc := false
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			usesProc = usesProc || strings.HasSuffix(p, "/internal/proc")
			if names, ok := forbidden[p]; ok {
				name := filepath.Base(p)
				if imp.Name != nil {
					name = imp.Name.Name
				}
				banned[name] = names
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			// The methods of exec.Cmd would start it without the parent
			// death signal. Only Run of this package takes an argument.
			if call, ok := n.(*ast.CallExpr); ok && usesProc && len(call.Args) == 0 {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && slices.Contains([]string{"Run", "Start", "Output", "CombinedOutput"}, sel.Sel.Name) {
					t.Errorf("%s: .%s(): run a command with proc.Run", fset.Position(sel.Pos()), sel.Sel.Name)
				}
			}
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok {
				for _, name := range banned[x.Name] {
					if sel.Sel.Name == name {
						t.Errorf("%s: %s.%s: start host commands through internal/proc", fset.Position(sel.Pos()), x.Name, name)
					}
				}
			}
			return true
		})
		return nil
	})
	require.NoError(t, err)
	assert.Greater(t, files, 50, "the whole module is checked")
}

// The engine, mise and openshell need the whole time to clean up (FR-011).
func TestGracePeriods(t *testing.T) {
	assert.Equal(t, 15*time.Second, Grace)
	for file, want := range map[string]string{"engine/exec.go": "proc.Grace,", "mise/lockcmd.go": "proc.Grace,", "gateway/openshell.go": "proc.Grace,"} {
		data, err := os.ReadFile(filepath.Join("..", filepath.FromSlash(file)))
		require.NoError(t, err)
		assert.Contains(t, string(data), want, file)
		assert.NotContains(t, string(data), "proc.GraceShort", file)
	}
}
