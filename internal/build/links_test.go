package build

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/engine"
	"github.com/rhuss/sandcast/internal/manifest"
	"github.com/rhuss/sandcast/internal/plan"
)

// TestLinksScript runs the 05-links script against a tree with everything
// it may meet: it removes only links that lead into the overmount home, and
// says so for each (spec 004 FR-019).
func TestLinksScript(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	home := filepath.Join(root, "sandbox")
	bin := filepath.Join(root, "usr", "local", "bin")
	for _, d := range []string{filepath.Join(home, "bin"), bin, filepath.Join(root, "opt")} {
		require.NoError(t, os.MkdirAll(d, 0o755))
	}
	inHome := filepath.Join(home, "bin", "python")
	require.NoError(t, os.WriteFile(inHome, []byte("x"), 0o755))
	at := func(name string) string { return filepath.Join(bin, name) }
	require.NoError(t, os.Symlink(inHome, at("python")))
	require.NoError(t, os.Symlink("../../../sandbox/missing/pip", at("pip")))
	require.NoError(t, os.WriteFile(at("file"), []byte("x"), 0o755))
	require.NoError(t, os.Symlink(at("file"), at("elsewhere")))
	require.NoError(t, os.Symlink(filepath.Join(home, "bin"), filepath.Join(root, "opt", "linked-dir")))
	require.NoError(t, os.Symlink(inHome, filepath.Join(home, "bin", "alias")))
	links := []string{at("python"), at("pip"), at("file"), at("elsewhere"), at("gone"), filepath.Join(root, "opt", "linked-dir", "alias")}

	out := runInstallScript(t, linksScript(home, links), nil)
	assert.Equal(t, strings.Join([]string{
		"sandcast: removed the link " + at("python") + " -> " + inHome,
		"sandcast: removed the link " + at("pip") + " -> " + filepath.Join(home, "missing", "pip"),
		"sandcast: kept " + at("file") + ", it is no link",
		"sandcast: kept " + at("elsewhere") + ", it no longer leads into " + home,
		"sandcast: kept " + at("gone") + ", it is no link",
		"sandcast: kept " + filepath.Join(root, "opt", "linked-dir", "alias") + ", its directory lies in " + home,
		"",
	}, "\n"), out)
	for _, p := range []string{at("python"), at("pip")} {
		_, err := os.Lstat(p)
		assert.ErrorIs(t, err, os.ErrNotExist, p)
	}
	for _, p := range []string{at("file"), at("elsewhere"), inHome, filepath.Join(home, "bin", "alias")} {
		_, err := os.Lstat(p)
		assert.NoError(t, err, p)
	}
	// A cached layer runs once; a second run is harmless.
	runInstallScript(t, linksScript(home, links), nil)
}

func TestAssembleLinksSection(t *testing.T) {
	p := testPlan(t)
	text, err := Assemble(p)
	require.NoError(t, err)
	assert.NotContains(t, text, "05-links", "no section without links")

	p.Image.RemovedLinks = []string{"/usr/local/bin/pip3", "/usr/local/bin/python"}
	text, err = Assemble(p)
	require.NoError(t, err)
	_, after, ok := strings.Cut(text, "\nFROM ")
	require.True(t, ok)
	lines := strings.Split(after, "\n")
	assert.Equal(t, []string{"", "# 05-links: links into the overmount home /sandbox that would win over the installed tools", "USER root", "RUN <<'SANDCAST_EOF'"}, lines[1:5], "directly after FROM and as root")
	assert.Contains(t, text, "for link in '/usr/local/bin/pip3' '/usr/local/bin/python'; do\n")

	p.Target = manifest.TargetContainer
	text, err = Assemble(p)
	require.NoError(t, err)
	assert.NotContains(t, text, "05-links")
}

// The planned removals are in the log before pass 1 starts, because a cached
// layer does not print its output again.
func TestRunLogsPlannedRemovals(t *testing.T) {
	o := testOptions(t, fakeEngine())
	o.Plan.Image.RemovedLinks = []string{"/usr/local/bin/python"}
	_, err := Run(context.Background(), o)
	require.NoError(t, err)
	log := readLog(t, o.Log)
	planned := strings.Index(log, "removing the link /usr/local/bin/python into the overmount home /sandbox\n")
	pass1 := strings.Index(log, "### sandcast pass 1")
	assert.True(t, planned >= 0 && planned < pass1, log)
}

// TestPathScriptFindsFirstHits runs the resolve script against a tree that
// stands for the finished stage: a file, a link elsewhere, a shim, a linked
// directory, a dangling link into the home, one elsewhere, and a tool in
// sbin only.
func TestPathScriptFindsFirstHits(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	home := filepath.Join(root, "sandbox")
	local, usr, linkdir := filepath.Join(root, "local"), filepath.Join(root, "usr"), filepath.Join(root, "linkdir")
	for _, d := range []string{filepath.Join(home, "bin"), local, usr} {
		require.NoError(t, os.MkdirAll(d, 0o755))
	}
	exe := func(p string) { require.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755)) }
	exe(filepath.Join(usr, "real"))
	exe(filepath.Join(usr, "moved"))
	exe(filepath.Join(home, "bin", "planted"))
	exe(filepath.Join(home, "bin", "onlyhome"))
	require.NoError(t, os.Symlink(filepath.Join(usr, "real"), filepath.Join(local, "alias")))
	require.NoError(t, os.Symlink(filepath.Join(home, "gone"), filepath.Join(local, "dangling")))
	exe(filepath.Join(usr, "dangling"))
	require.NoError(t, os.Symlink("/nowhere", filepath.Join(local, "moved")))
	require.NoError(t, os.Symlink(filepath.Join(home, "bin"), linkdir))
	p := &plan.Plan{Target: manifest.TargetOpenShell, BaseImage: plan.BaseImage{OvermountHome: home}, Components: []plan.Component{
		{Key: "a", InstallerKind: "script", Bins: []string{"real", "alias"}, Provides: []string{"dangling"}},
		{Key: "b", InstallerKind: "script", Bins: []string{"moved", "planted", "onlyhome", "absent"}, PathBins: []string{"moved", "planted", "onlyhome", "absent"}},
	}}
	path := strings.Join([]string{filepath.Join(home, "bin"), "relative", linkdir, local, usr, "/usr/bin", "/bin"}, ":")
	cmd := exec.Command("sh", "-c", ResolveScript(p))
	cmd.Env = []string{"PATH=" + path}
	out, err := cmd.Output()
	require.NoError(t, err)
	res, hits, err := ParseResolutions(out)
	require.NoError(t, err)
	assert.Len(t, res, 6, "one resolution per installed binary")
	got := map[string]string{}
	for _, h := range hits {
		if h.Order == orderImage {
			got[h.Bin] = strings.ReplaceAll(h.Path+" -> "+h.Target, root, "")
		}
	}
	assert.Equal(t, map[string]string{
		"real": "/usr/real -> /usr/real", "alias": "/local/alias -> /usr/real", "dangling": "/local/dangling -> /sandbox/gone",
		"moved": "/usr/moved -> /usr/moved", "planted": "/linkdir/planted -> /sandbox/bin/planted", "onlyhome": "/linkdir/onlyhome -> /sandbox/bin/onlyhome",
	}, got)
	p.Target = manifest.TargetContainer
	assert.NotContains(t, ResolveScript(p), "_first", "the container target has no workspace mount")
}

func TestCheckPaths(t *testing.T) {
	hit := func(c, bin, order, path, target string) PathHit {
		return PathHit{Component: c, Bin: bin, Order: order, Path: path, Target: target}
	}
	p := &plan.Plan{Target: manifest.TargetOpenShell, Components: []plan.Component{
		{Key: "free", Bins: []string{"free"}, Provides: []string{"extra"}},
		{Key: "covered", Bins: []string{"main", "second"}, PathBins: []string{"main", "second"}},
	}}
	ok := []PathHit{hit("covered", "main", orderSession, plan.MiseShimsDir+"/main", "/usr/local/bin/mise"), hit("covered", "second", orderImage, "/usr/bin/second", "/usr/bin/second")}
	notices, err := checkPaths(p, ok)
	require.NoError(t, err, "a component that is not covered may lack a hit")
	assert.Empty(t, notices)

	notices, err = checkPaths(p, []PathHit{hit("covered", "main", orderSbin, "/usr/sbin/main", "/usr/sbin/main")})
	require.NoError(t, err, "a copy in sbin counts")
	assert.Equal(t, []string{"workspace-path: covered: second is not on the PATH after the installation"}, notices)

	_, err = checkPaths(p, ok[1:])
	assert.EqualError(t, err, "component covered: main is not on the PATH after the installation, and the workspace hides the copy of the base image")

	for _, order := range []string{orderImage, orderSession} {
		for _, bin := range []string{"free", "extra"} {
			_, err = checkPaths(p, append(ok, hit("free", bin, order, "/usr/local/bin/"+bin, "/sandbox/x/"+bin)))
			assert.EqualError(t, err, "component free: "+bin+" leads into the overmount home /sandbox after the installation (/usr/local/bin/"+bin+" -> /sandbox/x/"+bin+"), so the mounted workspace would provide it")
		}
	}
	p.Target = manifest.TargetContainer
	_, err = checkPaths(p, nil)
	assert.NoError(t, err)
}

// A finding of the check fails the resolve phase and keeps the stage.
func TestRunFailsWhenABinaryLeadsIntoTheWorkspace(t *testing.T) {
	eng := fakeEngine()
	eng.RunFunc = func(engine.RunSpec) ([]byte, []byte, error) {
		return []byte(resolveOutput + `{"type":"path","component":"git","bin":"git","order":"image","path":"/usr/local/bin/git","target":"/sandbox/bin/git"}` + "\n"), nil, nil
	}
	o := testOptions(t, eng)
	res, err := Run(context.Background(), o)
	require.ErrorContains(t, err, "component git: git leads into the overmount home /sandbox")
	assert.Equal(t, "localhost/demo:sandcast-debug", res.StageImage)
	assert.Equal(t, 1, eng.CountOp("build"), "pass 2 does not run")
	assert.Contains(t, readLog(t, o.Log), "### sandcast resolve: ")
}
