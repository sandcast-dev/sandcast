package pipeline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/component"
	"github.com/rhuss/sandcast/internal/engine"
	"github.com/rhuss/sandcast/internal/engine/enginetest"
	"github.com/rhuss/sandcast/internal/fsutil"
	"github.com/rhuss/sandcast/internal/manifest"
	"github.com/rhuss/sandcast/internal/plan"
	"github.com/rhuss/sandcast/internal/probe"
)

// TestProbedDeltaReportsTheBaseImageAsIs checks that sandcast probe keeps
// its output: no lockfile comparison and no workspace rule, so a present
// component under the final user's home stays present and skipped.
func TestProbedDeltaReportsTheBaseImageAsIs(t *testing.T) {
	python := &component.Component{Key: "python", Installer: component.Installer{Mise: &component.MiseInstaller{Tool: "python"}}}
	p := &Probed{
		Target: manifest.TargetOpenShell,
		Wanted: []plan.Wanted{{Key: "python", Def: python}},
		Result: &probe.Result{
			Facts: probe.Facts{PackageManager: "apt-get", User: probe.User{Name: "sandbox", UID: 998, GID: 998, Home: "/sandbox"}},
			Checks: map[string]probe.CheckResult{"python": {
				ComponentKey: "python", Status: probe.StatusPresent, Version: "3.14.3",
				Path: "/sandbox/.venv/bin/python3", Bins: []probe.BinHits{{Name: "python", Paths: []string{"/sandbox/.venv/bin/python3"}}},
			}},
		},
	}
	// A component that exists only as a stored fragment has a check result
	// for the plan, and no delta entry.
	p.Wanted = append(p.Wanted, plan.Wanted{Key: "helix"})
	p.Result.Checks["helix"] = probe.CheckResult{ComponentKey: "helix", Status: probe.StatusMissing}
	entries, reasons := p.Delta()
	assert.Empty(t, reasons)
	assert.Equal(t, []plan.DeltaEntry{{ComponentKey: "python", Status: "present", InstalledVersion: "3.14.3", Action: plan.ActionSkip}}, entries)
}

// TestProbeCoversUndefinedComponents checks that a component without a
// definition is probed with the binaries its manifest entry declares, with or
// without a stored fragment, so the plan can judge links into the overmount
// home (spec 004 FR-018). A container probe has no such rule, and no probe
// reads a fragment.
func TestProbeCoversUndefinedComponents(t *testing.T) {
	root := t.TempDir()
	env := Env{Layout: fsutil.Layout{Root: root}, CacheDir: t.TempDir(), HostPlatform: "linux/arm64",
		Manifest: &manifest.Manifest{SchemaVersion: 1, Name: "demo", BaseImage: "registry.example.com/base:1", Platform: "linux/arm64",
			Components: []manifest.ComponentRef{{Key: "helix", Bins: []string{"hx", "hx-helper"}}, {Key: "old"}, {Key: "nothing"}},
			Targets:    manifest.Targets{OpenShell: &manifest.Target{Image: "localhost/demo"}}}}
	write := func(key, header string) {
		dir := env.Layout.FragmentsDir()
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, key+".containerfile"), []byte(header+"USER root\nRUN true\nUSER sandbox\n"), 0o644))
	}
	write("helix", "")
	write("old", "# sandcast-fragment: key=old status=superseded\n")
	var script string
	env.Engine = &enginetest.Fake{Digests: map[string]string{"registry.example.com/base:1": importDigest}, RunFunc: func(spec engine.RunSpec) ([]byte, []byte, error) {
		script = spec.Script
		return nil, nil, errors.New("stop here")
	}}
	_, err := ProbeBase(context.Background(), env, ProbeOptions{})
	require.ErrorContains(t, err, "stop here")
	assert.Contains(t, script, "_check 'helix' 'hx hx-helper' 'command -v hx && command -v hx-helper'")
	assert.Contains(t, script, "_check 'old' 'old' 'command -v old'")
	assert.Contains(t, script, "_check 'nothing' 'nothing' 'command -v nothing'")
	assert.Contains(t, script, "_ohome='/sandbox'\n")

	write("broken", "# sandcast-fragment: key=other status=active\n")
	_, err = ProbeBase(context.Background(), env, ProbeOptions{})
	require.ErrorContains(t, err, "stop here", "a broken fragment fails the plan, not the probe")
	env.Manifest.Targets = manifest.Targets{Container: &manifest.Target{Image: "localhost/demo"}}
	_, err = ProbeBase(context.Background(), env, ProbeOptions{})
	require.ErrorContains(t, err, "stop here")
	assert.NotContains(t, script, "_check 'helix'")
	assert.Contains(t, script, "_ohome=''\n")
}
