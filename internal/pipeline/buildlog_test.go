package pipeline

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/build"
	"github.com/rhuss/sandcast/internal/engine"
	"github.com/rhuss/sandcast/internal/engine/enginetest"
	"github.com/rhuss/sandcast/internal/plan"
)

var stageSuffixRe = regexp.MustCompile(`sandcast-stage-[0-9a-f]+`)

// markers returns the marker lines of build.log in dir, with the random
// suffix of the stage tag replaced by X.
func markers(t *testing.T, dir string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, build.BuildLogName))
	require.NoError(t, err)
	var out []string
	for _, l := range strings.Split(string(data), "\n") {
		if m, ok := strings.CutPrefix(l, "### sandcast "); ok {
			out = append(out, stageSuffixRe.ReplaceAllString(m, "sandcast-stage-X"))
		}
	}
	return out
}

func writeOldLog(t *testing.T, dir string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, build.BuildLogName), []byte("### sandcast push: old\n### sandcast done: succeeded\n"), 0o644))
}

func TestBuildLogMarkers(t *testing.T) {
	env, planned, eng := lockEnv(t)
	writeOldLog(t, planned.Dir)
	var during []string
	eng.BuildFunc = func(engine.BuildSpec) error {
		if during == nil {
			during = markers(t, planned.Dir)
		}
		return nil
	}
	_, err := Build(context.Background(), env, planned, BuildOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{
		"scan context: .sandcast/build/openshell",
		"pass 1: localhost/demo:sandcast-stage-X",
	}, during, "the earlier run is gone and the current phase is the last marker")
	assert.Equal(t, []string{
		"scan context: .sandcast/build/openshell",
		"pass 1: localhost/demo:sandcast-stage-X",
		"resolve: localhost/demo:sandcast-stage-X",
		"pass 2: localhost/demo:latest",
		"scan outputs: .sandcast/build/openshell",
		"done: succeeded",
	}, markers(t, planned.Dir))
}

// The log is started anew before the plan outputs are written, so a failure
// there does not leave the log of an earlier run.
func TestBuildLogStartsWithTheLock(t *testing.T) {
	env, planned, _ := lockEnv(t)
	writeOldLog(t, planned.Dir)
	require.NoError(t, os.MkdirAll(filepath.Join(env.Layout.Root, ".sandcast", ".gitignore", "x"), 0o755))
	_, err := Build(context.Background(), env, planned, BuildOptions{})
	require.Error(t, err)
	assert.Equal(t, []string{"scan context: .sandcast/build/openshell", "done: failed in scan context"}, markers(t, planned.Dir))
}

func TestBuildLogOutcomeNamesThePhase(t *testing.T) {
	boom, push := errors.New("boom hunter2"), true
	tests := []struct {
		name string
		prep func(t *testing.T, e *scriptedBuild)
		opts BuildOptions
		want string
	}{
		{"context", func(t *testing.T, e *scriptedBuild) {
			require.NoError(t, os.WriteFile(filepath.Join(e.dir, "notes.txt"), []byte("ghp_"+strings.Repeat("x", 36)+"\n"), 0o644))
		}, BuildOptions{}, "scan context"},
		{"pass 1", func(_ *testing.T, e *scriptedBuild) { e.build[1] = boom }, BuildOptions{}, "pass 1"},
		{"resolve", func(_ *testing.T, e *scriptedBuild) { e.run[1] = boom }, BuildOptions{}, "resolve"},
		{"pass 2", func(_ *testing.T, e *scriptedBuild) { e.build[2] = boom }, BuildOptions{}, "pass 2"},
		{"outputs", func(_ *testing.T, e *scriptedBuild) { e.output = "ghp_" + strings.Repeat("x", 36) + "\n" }, BuildOptions{}, "scan outputs"},
		{"verify", func(_ *testing.T, e *scriptedBuild) { e.run[2] = boom }, BuildOptions{Verify: true}, "verify"},
		{"push", func(_ *testing.T, e *scriptedBuild) {
			e.eng.PushFunc = func(string, io.Writer) (string, error) { e.onError(); return "", boom }
		}, BuildOptions{Push: &push}, "push"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newScriptedBuild(t)
			tt.prep(t, e)
			_, err := Build(context.Background(), e.env, e.planned, tt.opts)
			require.Error(t, err)
			ms := markers(t, e.dir)
			assert.Equal(t, "done: failed in "+tt.want, ms[len(ms)-1])
		})
		if tt.name == "context" || tt.name == "outputs" {
			continue
		}
		t.Run(tt.name+" interrupted", func(t *testing.T) {
			e := newScriptedBuild(t)
			tt.prep(t, e)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			e.onError = cancel
			_, err := Build(ctx, e.env, e.planned, tt.opts)
			require.Error(t, err)
			ms := markers(t, e.dir)
			assert.Equal(t, "done: interrupted in "+tt.want, ms[len(ms)-1])
		})
	}
}

// scriptedBuild is lockEnv with a component to verify and an engine whose
// n-th build or run call fails with the given error.
type scriptedBuild struct {
	env     Env
	planned *Planned
	eng     *enginetest.Fake
	dir     string
	build   map[int]error
	run     map[int]error
	output  string
	// checks answers the verify run; nil lets the check pass.
	checks  func(spec engine.RunSpec) []byte
	onError func()
}

func newScriptedBuild(t *testing.T) *scriptedBuild {
	t.Helper()
	env, planned, eng := lockEnv(t)
	require.NoError(t, os.MkdirAll(planned.Dir, 0o755))
	s := &scriptedBuild{env: env, planned: planned, eng: eng, dir: planned.Dir, build: map[int]error{}, run: map[int]error{}, onError: func() {}}
	planned.Plan.Components = append(planned.Plan.Components, toolComponent())
	builds, runs := 0, 0
	eng.BuildFunc = func(spec engine.BuildSpec) error {
		builds++
		_, _ = spec.Log.Write([]byte(s.output))
		if err := s.build[builds]; err != nil {
			s.onError()
			return err
		}
		return nil
	}
	eng.RunFunc = func(spec engine.RunSpec) ([]byte, []byte, error) {
		runs++
		if err := s.run[runs]; err != nil {
			s.onError()
			return nil, nil, err
		}
		if runs == 1 {
			return []byte(`{"component":"tool","bin":"tool","path":"/usr/bin/tool","method":"command-v"}` + "\n"), nil, nil
		}
		if s.checks != nil {
			return s.checks(spec), nil, nil
		}
		return passingChecks(spec), nil, nil
	}
	return s
}

// toolComponent is a component whose image and session checks run tool.
func toolComponent() plan.Component {
	return plan.Component{
		Key: "tool", Tier: "project", SourceFile: "x", InstallerKind: "script", Action: plan.ActionSkip,
		Bins: []string{"tool"}, Check: plan.Check{Command: "tool --version"},
	}
}

var checkKeyRe = regexp.MustCompile(`(?m)^_check '?([a-z][a-z0-9.-]*)'? `)

// checkLines answers every check of a verify script with the exit code.
func checkLines(spec engine.RunSpec, exit int) []byte {
	var out strings.Builder
	for _, m := range checkKeyRe.FindAllStringSubmatch(spec.Script, -1) {
		fmt.Fprintf(&out, `{"type":"check","key":%q,"exit":%d,"path":"/usr/bin/tool","out":"tool 1.0"}`+"\n", m[1], exit)
	}
	return []byte(out.String())
}

func passingChecks(spec engine.RunSpec) []byte { return checkLines(spec, 0) }

// An archive that cannot be scanned is named on stderr before pass 1 and
// once in the notices of the build, and the plan file does not name it.
func TestBuildReportsUnscannedArchives(t *testing.T) {
	e := newScriptedBuild(t)
	src := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(src, "x.tar.xz"), []byte("\xfd7zXZ\x00rest"), 0o644))
	e.planned.Plan.Harnesses = []plan.Harness{{Name: "claude-code", Component: "tool", Files: []plan.ContextFile{{Path: "harness/s", Source: src}}}}
	var stderr []string
	e.env.Logf = func(format string, args ...any) {
		assert.Zero(t, e.eng.CountOp("build"))
		stderr = append(stderr, fmt.Sprintf(format, args...))
	}
	built, err := Build(context.Background(), e.env, e.planned, BuildOptions{})
	require.NoError(t, err)
	want := "unscanned-archive: harness/s/x.tar.xz: unsupported format xz; its content was not checked completely for credentials"
	assert.Equal(t, []string{"notice: " + want}, stderr)
	assert.Equal(t, []string{want}, built.Build.Notices)
	data, err := os.ReadFile(filepath.Join(e.dir, plan.PlanFile))
	require.NoError(t, err)
	assert.NotContains(t, string(data), "unscanned")
}
