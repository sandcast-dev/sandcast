package build

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/engine"
	"github.com/rhuss/sandcast/internal/engine/enginetest"
	"github.com/rhuss/sandcast/internal/profile"
	"github.com/rhuss/sandcast/internal/verify"
)

// The tests in this file run one step of a build each. The order of the
// steps and what a failure leaves behind are covered in build_test.go.

func testRun(t *testing.T, eng engine.Engine) (*run, *bytes.Buffer) {
	t.Helper()
	o := testOptions(t, eng)
	log := &bytes.Buffer{}
	return &run{Options: o, log: log, stage: "localhost/demo:sandcast-stage-test", res: &Result{
		Image:         o.Ref(),
		Containerfile: filepath.Join(o.Dir, ContainerfileName),
		BuildLog:      filepath.Join(o.Dir, BuildLogName),
	}}, log
}

func TestStepPrepareContext(t *testing.T) {
	r, _ := testRun(t, fakeEngine())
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
	r, _ := testRun(t, fakeEngine())
	secret := []byte("token ghp_" + strings.Repeat("x", 36) + "\n")
	for _, f := range []string{BuildLogName, verify.FileName, FinalContainerfileName, ProfilesDirName + "/x.yaml"} {
		p := filepath.Join(r.Dir, f)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, secret, 0o644))
	}
	require.NoError(t, r.scanContext())
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "notes.txt"), secret, 0o644))
	var se *SecretError
	require.ErrorAs(t, r.scanContext(), &se)
	require.Len(t, se.Findings, 1)
	assert.Contains(t, se.Findings[0], "notes.txt (line 1)")
}

func TestStepBuildStage(t *testing.T) {
	eng := fakeEngine()
	r, log := testRun(t, eng)
	r.NoCacheLayers = true
	require.NoError(t, r.buildStage(context.Background()))
	assert.Equal(t, "### sandcast pass 1: "+r.stage+"\nfake build ok\n", log.String())
	spec := eng.Calls()[0].Build
	assert.Equal(t, []string{r.stage}, spec.Tags)
	assert.Equal(t, r.res.Containerfile, spec.Containerfile)
	assert.True(t, spec.NoCache)
}

func TestStepAdaptProfiles(t *testing.T) {
	r, _ := testRun(t, fakeEngine())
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
	r, log := testRun(t, eng)
	require.NoError(t, r.buildFinal(context.Background(), `{"ids":[]}`))
	assert.True(t, strings.HasPrefix(log.String(), "### sandcast pass 2: localhost/demo:latest\n"))
	spec := eng.Calls()[0].Build
	assert.Equal(t, `{"ids":[]}`, spec.Labels[LabelProfilesIndex])
	text, err := os.ReadFile(spec.Containerfile)
	require.NoError(t, err)
	assert.Contains(t, string(text), "\nFROM "+r.stage+"\n")
}

func TestStepCleanupStageNotesFailures(t *testing.T) {
	r, log := testRun(t, &tagFailEngine{Fake: &enginetest.Fake{}})
	r.KeepStage = true
	r.cleanupStage(context.Background())
	assert.Equal(t, r.stage, r.res.StageImage, "the tag that still exists is reported")
	assert.Contains(t, log.String(), "warning: could not tag "+r.stage)
}
