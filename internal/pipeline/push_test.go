package pipeline

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/engine"
	"github.com/rhuss/sandcast/internal/verify"
)

func TestResolvePush(t *testing.T) {
	yes, no := true, false
	tests := []struct {
		name   string
		flag   *bool
		target bool
		want   bool
	}{
		{"flag unset, target off", nil, false, false},
		{"flag unset, target on", nil, true, true},
		{"--push, target off", &yes, false, true},
		{"--push=false, target on", &no, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolvePush(tt.flag, tt.target); got != tt.want {
				t.Errorf("resolvePush = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestBuildPushesOnlyAfterVerify covers FR-006 and SC-004: a requested push
// starts after verify has passed, whatever asked for it, and never after a
// verify that failed or could not run. Without verify it follows the output
// scan.
func TestBuildPushesOnlyAfterVerify(t *testing.T) {
	yes, no := true, false
	const image = "localhost/demo:latest"
	failing := func(spec engine.RunSpec) []byte { return checkLines(spec, 1) }
	tests := []struct {
		name   string
		opts   BuildOptions
		target bool
		prep   func(e *scriptedBuild)
		pushed bool
		// unpushed is set when the push phase ends before the engine pushes.
		unpushed bool
		phases   []string
		check    func(t *testing.T, err error)
	}{
		{name: "verify passes", opts: BuildOptions{Verify: true, Push: &yes}, pushed: true, phases: []string{"verify", "push", "done: succeeded"}},
		{name: "push through the target field", opts: BuildOptions{Verify: true}, target: true, pushed: true, phases: []string{"verify", "push", "done: succeeded"}},
		{name: "push switched off", opts: BuildOptions{Verify: true, Push: &no}, target: true, phases: []string{"verify", "done: succeeded"}},
		{name: "push without verify", opts: BuildOptions{Push: &yes}, pushed: true, phases: []string{"push", "done: succeeded"}},
		{name: "a check fails", opts: BuildOptions{Verify: true, Push: &yes}, prep: func(e *scriptedBuild) { e.checks = failing },
			phases: []string{"verify", "done: failed in verify"}, check: func(t *testing.T, err error) { require.ErrorIs(t, err, verify.ErrChecksFailed) }},
		{name: "a check fails, target field", opts: BuildOptions{Verify: true}, target: true, prep: func(e *scriptedBuild) { e.checks = failing },
			phases: []string{"verify", "done: failed in verify"}, check: func(t *testing.T, err error) { require.ErrorIs(t, err, verify.ErrChecksFailed) }},
		{name: "verify cannot run", opts: BuildOptions{Verify: true, Push: &yes}, prep: func(e *scriptedBuild) { e.run[2] = errors.New("engine broke") },
			phases: []string{"verify", "done: failed in verify"}, check: func(t *testing.T, err error) { require.ErrorContains(t, err, "engine broke") }},
		{name: "the build directory becomes a link", opts: BuildOptions{Verify: true, Push: &yes}, prep: func(e *scriptedBuild) {
			builds, build := 0, e.eng.BuildFunc
			e.eng.BuildFunc = func(spec engine.BuildSpec) error {
				if builds++; builds == 2 {
					if err := errors.Join(os.Rename(e.dir, e.dir+"-moved"), os.Symlink(e.dir+"-moved", e.dir)); err != nil {
						return err
					}
				}
				return build(spec)
			}
		}, phases: []string{"verify", "done: failed in verify"}, check: func(t *testing.T, err error) { require.ErrorAs(t, err, new(*UsageError)) }},
		{name: "another build takes the tag during verify", opts: BuildOptions{Verify: true, Push: &yes}, prep: func(e *scriptedBuild) {
			e.checks = func(spec engine.RunSpec) []byte {
				e.eng.ImageIDs = map[string]string{image: "sha256:other"}
				return passingChecks(spec)
			}
		}, phases: []string{"verify", "push", "done: failed in push"}, unpushed: true, check: func(t *testing.T, err error) { require.ErrorContains(t, err, "another build replaced it") }},
		{name: "push fails", opts: BuildOptions{Push: &yes}, prep: func(e *scriptedBuild) { e.eng.PushErr = map[string]error{image: errors.New("denied")} },
			phases: []string{"push", "done: failed in push"}, check: func(t *testing.T, err error) { require.ErrorContains(t, err, "push "+image+": denied") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newScriptedBuild(t)
			e.env.Manifest.Target(e.planned.Plan.Target).Push = tt.target
			if tt.prep != nil {
				tt.prep(e)
			}
			built, err := Build(context.Background(), e.env, e.planned, tt.opts)
			if tt.check != nil {
				tt.check(t, err)
			} else {
				require.NoError(t, err)
			}
			require.NotNil(t, built.Build)
			assert.Equal(t, tt.pushed, built.Build.Pushed)
			wantPushes := 0
			if tt.phases[len(tt.phases)-2] == "push" && !tt.unpushed {
				wantPushes = 1
			}
			assert.Equal(t, wantPushes, e.eng.CountOp("push"))
			assert.Contains(t, e.eng.ImageNames(), image, "the built image stays")
			var got []string
			for _, m := range markers(t, e.dir)[5:] {
				if m == "verify: "+image || m == "push: "+image {
					m = m[:len(m)-len(": "+image)]
				}
				got = append(got, m)
			}
			assert.Equal(t, tt.phases, got)
		})
	}
}

// A panic is no outcome: the log then looks like that of a killed build.
func TestBuildLogHasNoOutcomeAfterAPanic(t *testing.T) {
	e := newScriptedBuild(t)
	e.eng.PushFunc = func(string, io.Writer) (string, error) { panic("bug") }
	yes := true
	assert.Panics(t, func() { _, _ = Build(context.Background(), e.env, e.planned, BuildOptions{Push: &yes}) })
	ms := markers(t, e.dir)
	assert.Equal(t, "push: localhost/demo:latest", ms[len(ms)-1])
}
