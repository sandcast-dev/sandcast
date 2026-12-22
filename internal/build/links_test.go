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
	// A link to a planned link that sorts before it, and a link that only leads
	// through the home.
	require.NoError(t, os.Symlink("python", at("python3")))
	require.NoError(t, os.Symlink(at("file"), filepath.Join(home, "bin", "step")))
	require.NoError(t, os.Symlink(filepath.Join(home, "bin", "step"), at("through")))
	links := []string{at("python"), at("python3"), at("through"), at("pip"), at("file"), at("elsewhere"), at("gone"), filepath.Join(root, "opt", "linked-dir", "alias")}

	out := runInstallScript(t, linksScript(home, links), nil)
	assert.Equal(t, strings.Join([]string{
		"sandcast: kept " + at("file") + ", it is no link",
		"sandcast: kept " + at("elsewhere") + ", it no longer leads into " + home,
		"sandcast: kept " + at("gone") + ", it is no link",
		"sandcast: kept " + filepath.Join(root, "opt", "linked-dir", "alias") + ", its directory lies in " + home,
		"sandcast: removed the link " + at("python") + " -> " + inHome,
		"sandcast: removed the link " + at("python3") + " -> " + inHome,
		"sandcast: removed the link " + at("through") + " -> " + filepath.Join(home, "bin", "step"),
		"sandcast: removed the link " + at("pip") + " -> " + filepath.Join(home, "missing", "pip"),
		"",
	}, "\n"), out)
	for _, p := range []string{at("python"), at("python3"), at("through"), at("pip")} {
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
	path := strings.Join([]string{filepath.Join(home, "bin"), "relative", local, usr, linkdir, "/usr/bin", "/bin"}, ":")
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

// firstHits runs the resolve script of p and returns the hits. sbin stands
// for the directories for administration tools.
func firstHits(t *testing.T, p *plan.Plan, path, sbin string) []PathHit {
	t.Helper()
	cmd := exec.Command("sh", "-c", strings.Replace(ResolveScript(p), "/usr/sbin:/sbin", sbin, 1))
	cmd.Env = []string{"PATH=" + path}
	out, err := cmd.Output()
	require.NoError(t, err)
	_, hits, err := ParseResolutions(out)
	require.NoError(t, err)
	return hits
}

func linkTree(t *testing.T, dirs ...string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	for _, d := range dirs {
		require.NoError(t, os.MkdirAll(filepath.Join(root, d), 0o755))
	}
	return root
}

func exeFile(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755))
}

// The session order searches the base image directories that the PATH of the
// process lacks, and a covered binary counts when it is in sbin only.
func TestPathScriptSessionAndSbin(t *testing.T) {
	root := linkTree(t, "sandbox", "sess", "sbin")
	home, sess, sbin := filepath.Join(root, "sandbox"), filepath.Join(root, "sess"), filepath.Join(root, "sbin")
	require.NoError(t, os.Symlink(filepath.Join(home, "gone"), filepath.Join(sess, "sc-tool")))
	exeFile(t, filepath.Join(sbin, "sc-adm"))
	p := &plan.Plan{Target: manifest.TargetOpenShell, BaseImage: plan.BaseImage{OvermountHome: home}, ImageFacts: plan.ImageFacts{Path: []string{sess}},
		Components: []plan.Component{{Key: "a", InstallerKind: "script", Bins: []string{"sc-tool"}}, {Key: "b", InstallerKind: "script", Bins: []string{"sc-adm"}, PathBins: []string{"sc-adm"}}}}
	assert.Equal(t, []PathHit{
		{Component: "a", Bin: "sc-tool", Order: orderSession, Path: filepath.Join(sess, "sc-tool"), Target: filepath.Join(home, "gone"), Home: true},
		{Component: "b", Bin: "sc-adm", Order: orderSbin, Path: filepath.Join(sbin, "sc-adm"), Target: filepath.Join(sbin, "sc-adm")},
	}, firstHits(t, p, "/usr/bin:/bin", sbin))
	assert.Contains(t, ResolveScript(p), "_session='"+plan.MiseShimsDir+":"+sess+":/usr/local/bin:/usr/bin:/bin'\n", "the shims come first")
}

// TestCheckPathsFindsHiddenWaysIntoTheHome builds trees in which the
// workspace could supply a binary although no hit ends in the home.
func TestCheckPathsFindsHiddenWaysIntoTheHome(t *testing.T) {
	components := []plan.Component{{Key: "a", InstallerKind: "script", Bins: []string{"sc-tool"}, Provides: []string{"sc-absent"}}}
	check := func(t *testing.T, home, path string, env ...plan.EnvVar) error {
		p := &plan.Plan{Target: manifest.TargetOpenShell, BaseImage: plan.BaseImage{OvermountHome: home}, Components: components, Image: plan.ImageSetup{Env: env}}
		_, err := checkPaths(p, firstHits(t, p, path+":/usr/bin:/bin", "/nowhere"))
		return err
	}
	t.Run("a link that leads through the home", func(t *testing.T) {
		root := linkTree(t, "sandbox/bin", "local", "usr")
		home, local, usr := filepath.Join(root, "sandbox"), filepath.Join(root, "local"), filepath.Join(root, "usr")
		exeFile(t, filepath.Join(usr, "real"))
		require.NoError(t, os.Symlink(filepath.Join(usr, "real"), filepath.Join(home, "bin", "sc-tool")))
		require.NoError(t, os.Symlink(filepath.Join(home, "bin", "sc-tool"), filepath.Join(local, "sc-tool")))
		assert.ErrorContains(t, check(t, home, local), "sc-tool leads into the overmount home "+home+" after the installation ("+filepath.Join(local, "sc-tool")+" -> "+filepath.Join(home, "bin", "sc-tool")+")")
	})
	t.Run("a linked directory in front of the binary", func(t *testing.T) {
		root := linkTree(t, "sandbox/tools", "usr")
		home, linked, usr := filepath.Join(root, "sandbox"), filepath.Join(root, "linked"), filepath.Join(root, "usr")
		exeFile(t, filepath.Join(usr, "sc-tool"))
		require.NoError(t, os.Symlink(filepath.Join(home, "tools"), linked))
		err := check(t, home, linked+":"+usr)
		assert.ErrorContains(t, err, "("+filepath.Join(linked, "sc-tool")+" -> "+filepath.Join(home, "tools", "sc-tool")+")")
		assert.NotContains(t, err.Error(), "sc-absent", "a name without any hit changes nothing")
		assert.NoError(t, check(t, home, usr+":"+linked), "behind the binary it does no harm")
	})
	t.Run("a home below a link", func(t *testing.T) {
		root := linkTree(t, "var/home/dev/bin", "local", "usr")
		require.NoError(t, os.Symlink(filepath.Join(root, "var", "home"), filepath.Join(root, "home")))
		home, local := filepath.Join(root, "home", "dev"), filepath.Join(root, "local")
		for _, target := range []string{filepath.Join(home, "bin", "x"), filepath.Join(root, "var", "home", "dev", "bin", "x")} {
			link := filepath.Join(local, "sc-tool")
			_ = os.Remove(link)
			require.NoError(t, os.Symlink(target, link))
			assert.ErrorContains(t, check(t, home, local), "sc-tool leads into the overmount home", target)
		}
	})
	t.Run("uv's directory", func(t *testing.T) {
		root := linkTree(t, "sandbox/py", "usr")
		home, py, usr := filepath.Join(root, "sandbox"), filepath.Join(root, "py"), filepath.Join(root, "usr")
		require.NoError(t, os.Symlink(filepath.Join(home, "py"), py))
		assert.EqualError(t, check(t, home, usr, plan.EnvVar{Name: plan.UVPythonDirVar, Value: py}),
			"UV_PYTHON_INSTALL_DIR="+py+" leads into the overmount home "+home+" ("+filepath.Join(home, "py")+"), so uv would run an interpreter of the mounted workspace")
		assert.NoError(t, check(t, home, usr, plan.EnvVar{Name: plan.UVPythonDirVar, Value: filepath.Join(root, "missing")}))
	})
}
