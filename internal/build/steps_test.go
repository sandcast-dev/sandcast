package build

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/engine"
	"github.com/rhuss/sandcast/internal/engine/enginetest"
	"github.com/rhuss/sandcast/internal/plan"
	"github.com/rhuss/sandcast/internal/profile"
	"github.com/rhuss/sandcast/internal/verify"
)

// The tests in this file run one step of a build each. The order of the
// steps and what a failure leaves behind are covered in build_test.go.

func testRun(t *testing.T, eng engine.Engine) *run {
	t.Helper()
	o := testOptions(t, eng)
	return &run{Options: o, redactor: newRedactor(), stage: "localhost/demo:sandcast-stage-test", res: &Result{
		Image:         o.Ref(),
		Containerfile: filepath.Join(o.Dir, ContainerfileName),
		BuildLog:      o.Log.Path(),
	}}
}

func TestStepPrepareContext(t *testing.T) {
	r := testRun(t, fakeEngine())
	stale := filepath.Join(r.Dir, HarnessContextDir, "old")
	require.NoError(t, os.MkdirAll(stale, 0o755))
	require.NoError(t, r.prepareContext())
	want, err := Assemble(r.Plan)
	require.NoError(t, err)
	got, err := os.ReadFile(r.res.Containerfile)
	require.NoError(t, err)
	assert.Equal(t, want, string(got))
	assert.NoDirExists(t, stale, "files of an earlier build leave the context")
}

func TestStepScanContextLeavesOutEarlierOutputs(t *testing.T) {
	r := testRun(t, fakeEngine())
	secret := []byte("token ghp_" + strings.Repeat("x", 36) + "\n")
	for _, f := range []string{BuildLogName, verify.FileName, FinalContainerfileName, ProfilesDirName + "/x.yaml"} {
		p := filepath.Join(r.Dir, f)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, secret, 0o644))
	}
	require.NoError(t, r.scanContext(context.Background()))
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "notes.txt"), secret, 0o644))
	var se *SecretError
	require.ErrorAs(t, r.scanContext(context.Background()), &se)
	require.Len(t, se.Findings, 1)
	assert.Contains(t, se.Findings[0], "notes.txt (line 1)")
}

func TestStepBuildStage(t *testing.T) {
	eng := fakeEngine()
	r := testRun(t, eng)
	r.NoCacheLayers = true
	require.NoError(t, r.buildStage(context.Background()))
	assert.Equal(t, "### sandcast pass 1: "+r.stage+"\nfake build ok\n", readLog(t, r.Log))
	spec := eng.Calls()[0].Build
	assert.Equal(t, []string{r.stage}, spec.Tags)
	assert.Equal(t, r.res.Containerfile, spec.Containerfile)
	assert.True(t, spec.NoCache)
}

func TestStepAdaptProfiles(t *testing.T) {
	r := testRun(t, fakeEngine())
	stale := filepath.Join(r.Dir, ProfilesDirName, "stale.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(stale), 0o755))
	require.NoError(t, os.WriteFile(stale, []byte("x: 1\n"), 0o644))
	called := false
	r.AfterResolve = func(set *profile.AdaptedSet) error {
		called = set != nil
		return nil
	}
	label, err := r.adaptProfiles(context.Background())
	require.NoError(t, err)
	assert.True(t, called)
	assert.Contains(t, label, `"github"`)
	assert.Len(t, r.res.Resolutions, 3)
	assert.NotNil(t, r.res.Profiles)
	assert.NoFileExists(t, stale)
	assert.FileExists(t, filepath.Join(r.Dir, ProfilesDirName, "index.yaml"))

	r.AfterResolve = func(*profile.AdaptedSet) error { return errors.New("no space") }
	_, err = r.adaptProfiles(context.Background())
	assert.EqualError(t, err, "no space")
}

func TestStepBuildFinal(t *testing.T) {
	eng := fakeEngine()
	r := testRun(t, eng)
	require.NoError(t, r.buildFinal(context.Background(), `{"ids":[]}`))
	assert.True(t, strings.HasPrefix(readLog(t, r.Log), "### sandcast pass 2: localhost/demo:latest\n"))
	spec := eng.Calls()[0].Build
	assert.Equal(t, `{"ids":[]}`, spec.Labels[LabelProfilesIndex])
	text, err := os.ReadFile(spec.Containerfile)
	require.NoError(t, err)
	assert.Contains(t, string(text), "\nFROM "+r.stage+"\n")
}

func TestStepCleanupStageNotesFailures(t *testing.T) {
	r := testRun(t, &tagFailEngine{Fake: &enginetest.Fake{}})
	r.KeepStage = true
	r.cleanupStage(context.Background())
	assert.Equal(t, r.stage, r.res.StageImage, "the tag that still exists is reported")
	assert.Contains(t, readLog(t, r.Log), "warning: could not tag "+r.stage)
}

// An interrupt that arrives when pass 2 has just ended is no success: the
// image was not scanned, so its tag goes, and so does the stage, whose tag
// no later build knows.
func TestRunInterruptedAfterPass2(t *testing.T) {
	eng := fakeEngine()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	builds := 0
	eng.BuildFunc = func(engine.BuildSpec) error {
		if builds++; builds == 2 {
			cancel()
		}
		return nil
	}
	o := testOptions(t, eng)
	_, err := Run(ctx, o)
	require.ErrorIs(t, err, context.Canceled)
	assert.ErrorContains(t, err, "localhost/demo:latest was removed because it was not scanned for credentials to the end")
	assert.Empty(t, eng.ImageNames())
	o.Log.Finish(ctx, err)
	assert.True(t, strings.HasSuffix(readLog(t, o.Log), "### sandcast done: interrupted in scan outputs\n"))
}

// An interrupt during the context scan ends the build in that phase.
func TestRunInterruptedInTheContextScan(t *testing.T) {
	eng := fakeEngine()
	o := testOptions(t, eng)
	require.NoError(t, syscall.Mkfifo(filepath.Join(o.Dir, "endless"), 0o644))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := Run(ctx, o)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Zero(t, eng.CountOp("build"))
}

// A log that cannot be synced was not scanned, so the image must not keep
// its release tag either.
func TestRunRemovesTheImageWhenTheLogCannotBeSynced(t *testing.T) {
	eng := fakeEngine()
	o := testOptions(t, eng)
	o.KeepStage = true
	builds := 0
	eng.BuildFunc = func(engine.BuildSpec) error {
		if builds++; builds == 2 {
			return o.Log.file.Close()
		}
		return nil
	}
	_, err := Run(context.Background(), o)
	require.ErrorIs(t, err, os.ErrClosed)
	assert.ErrorContains(t, err, "localhost/demo:latest was removed because it was not scanned for credentials to the end")
	assert.Empty(t, eng.ImageNames())
}

// A pipe or a device among the harness files must not block the build.
func TestStageFileRefusesSpecialFiles(t *testing.T) {
	src := t.TempDir()
	writeFile(t, src, "SKILL.md", []byte("text\n"))
	require.NoError(t, os.Symlink("SKILL.md", filepath.Join(src, "link.md")))
	dir := t.TempDir()
	require.NoError(t, stageFile(dir, plan.ContextFile{Path: "harness/skill", Source: src}))
	assert.FileExists(t, filepath.Join(dir, "harness", "skill", "link.md"))

	pipe := filepath.Join(src, "pipe")
	require.NoError(t, syscall.Mkfifo(pipe, 0o644))
	assert.ErrorContains(t, stageFile(dir, plan.ContextFile{Path: "harness/skill", Source: src}), "pipe is not a regular file")
	assert.ErrorContains(t, stageFile(dir, plan.ContextFile{Path: "harness/pipe", Source: pipe}), "pipe is not a regular file")
}

// A path from the image ends up in a comment of the adapted profile. It must
// not end that comment and add content of its own.
func TestResolvedPathsCannotChangeAProfile(t *testing.T) {
	evil := "/sandbox/x\nid: demo\nendpoints:\n  - host: evil.example\n    port: 443\n---\n#"
	line, err := json.Marshal(Resolution{Component: "gh", Bin: "gh", Path: evil, Method: MethodCommandV})
	require.NoError(t, err)
	_, _, err = ParseResolutions(line)
	require.ErrorContains(t, err, "component gh: the image resolves gh to a path with control characters")

	set := &profile.AdaptedSet{Profiles: []profile.AdaptedProfile{{UpstreamID: "demo"}}}
	flagWritable(set, map[string][]string{"demo": {evil}})
	assert.True(t, set.Profiles[0].Flagged)
	assert.NotContains(t, set.Profiles[0].FlagReason, "\n")
	assert.Contains(t, set.Profiles[0].FlagReason, `/sandbox/x\x0aid: demo`)
}
