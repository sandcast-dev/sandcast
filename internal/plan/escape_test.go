package plan

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/manifest"
	"github.com/rhuss/sandcast/internal/probe"
)

// TestBuildEscapesControlCharacters checks that text of the base image that
// ends up in a notice or an unresolved reason is escaped when it is created
// (spec 004 FR-017), so every output shows the same.
func TestBuildEscapesControlCharacters(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	in.Probe.Facts.Path = []string{"/sandbox/\x1b[2Jbin", "/usr/bin"}
	in.Probe.Facts.Env = []probe.EnvVar{{Name: "EVIL", Value: "/sandbox/\u202egnp.\u009b"}}
	in.Probe.Checks["git"] = probe.CheckResult{ComponentKey: "git", Status: probe.StatusPresent, Version: "2.43.0",
		Bins: []probe.BinHits{{Name: "git", Paths: []string{"/sandbox/\x1b]0;title\x07/git"}}}}
	in.Notices = append(in.Notices, "from outside \x7f")
	p, err := Build(in)
	require.NoError(t, err)
	joined := strings.Join(p.Notices, "\n")
	assert.Contains(t, joined, `base image PATH directory /sandbox/\x1b[2Jbin lies under`)
	assert.Contains(t, joined, `base image variable EVIL=/sandbox/\u202egnp.\x9b points under`)
	assert.Contains(t, joined, `component git was found only under /sandbox/\x1b]0;title\x07/git (hidden`)
	assert.Contains(t, joined, `from outside \x7f`)
	assert.NotContains(t, joined, "\x1b")

	in.Probe.Facts.PackageManager = PackageManagerNone
	in.Wanted = append(in.Wanted, Wanted{Key: "zz\x1b"})
	p, err = Build(in)
	require.NoError(t, err)
	for _, u := range p.Unresolved {
		assert.NotContains(t, u.Reason, "\x1b")
	}
	data, err := Encode(p)
	require.NoError(t, err)
	loaded, err := Decode(data, "plan.yaml")
	require.NoError(t, err)
	assert.Equal(t, p.Notices, loaded.Notices, "the plan file shows the same text")
	assert.NotContains(t, strings.Join(loaded.Notices, "\n"), "\x1b")
}

func TestNoticeEscapes(t *testing.T) {
	assert.Equal(t, `workspace-path: image: a\x1bb\x0ac`, Notice(NoticeWorkspacePath, NoticeSubjectImage, "a\x1bb\nc"))
}

// A reason quotes the version that a tool of the base image prints, and an
// error of the overmount guard the value of a variable.
func TestBuildEscapesReasonsAndErrors(t *testing.T) {
	m := testManifest()
	m.Components[3].Version = "2"
	in := testInputs(t, m, nil)
	in.Probe.Checks["mytool"] = probe.CheckResult{ComponentKey: "mytool", Status: probe.StatusIncompatible, Version: "1\x1b[2J"}
	p, err := Build(in)
	require.NoError(t, err)
	var reasons []string
	for _, u := range p.Unresolved {
		reasons = append(reasons, u.Reason)
	}
	assert.Contains(t, strings.Join(reasons, "\n"), `1\x1b[2J`)
	assert.NotContains(t, strings.Join(reasons, "\n"), "\x1b")

	for value, want := range map[string]string{
		"/sandbox/\x1b[2Jrc": `image env BASH_ENV=/sandbox/\x1b[2Jrc points under`,
		"$HOME/\x1b[2Jrc":    `image env BASH_ENV=$HOME/\x1b[2Jrc is not a plain absolute path`,
	} {
		p := &Plan{Target: manifest.TargetOpenShell, Image: ImageSetup{Env: []EnvVar{{Name: "BASH_ENV", Value: value}}}}
		assert.ErrorContains(t, checkOvermountGuard(p, DefaultOvermountHome, nil), want)
	}
}
