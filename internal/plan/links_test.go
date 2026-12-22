package plan

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/component"
	"github.com/rhuss/sandcast/internal/manifest"
	"github.com/rhuss/sandcast/internal/probe"
)

// hits builds the probe result of one binary from "path" or "path -> target"
// entries: on PATH, dangling on PATH ("?" in front) and in a default session
// directory that PATH lacks ("+" in front, "+?" for a dangling link).
func hits(name string, entries ...string) probe.BinHits {
	b := probe.BinHits{Name: name}
	for _, e := range entries {
		e, session := strings.CutPrefix(e, "+")
		e, dangling := strings.CutPrefix(e, "?")
		p, target, ok := strings.Cut(e, " -> ")
		if !ok {
			target = p
		}
		switch {
		case session:
			b.Session = append(b.Session, probe.Link{Path: p, Target: target, Dangling: dangling})
		case dangling:
			b.Dangling = append(b.Dangling, probe.Link{Path: p, Target: target})
		default:
			b.Paths, b.Real = append(b.Paths, p), append(b.Real, target)
		}
	}
	return b
}

// TestDeltaForLinks covers FR-018: which links into the overmount home make
// a component count as linked, for every installer kind.
func TestDeltaForLinks(t *testing.T) {
	std := []string{"/sandbox/.venv/bin", "/usr/local/bin", "/usr/bin", "/bin"}
	const link = "/usr/local/bin/tool -> /sandbox/bin/tool"
	script := func() *component.Component {
		return &component.Component{Key: "tool", Installer: component.Installer{Script: &component.ScriptInstaller{Run: "true"}}, Check: component.Check{Command: "tool"}}
	}
	provides := func(c *component.Component) *component.Component {
		c.Installer = component.Installer{Script: &component.ScriptInstaller{Run: "true", Bins: []string{"tool"}}}
		c.Provides = []string{"tool", "tool-extra"}
		return c
	}
	present, missing, incompatible := probe.StatusPresent, probe.StatusMissing, probe.StatusIncompatible
	tests := []struct {
		name    string
		comp    *component.Component
		status  probe.Status
		path    []string
		bins    []probe.BinHits
		locked  string
		action  string
		want    string // status, "" for the probed one
		covered bool
		ignored []string
		links   []string
	}{
		{name: "script", comp: script(), status: present, bins: []probe.BinHits{hits("tool", link, "/usr/bin/tool")},
			action: ActionInstall, want: "missing", covered: true, ignored: []string{link}, links: []string{"/usr/local/bin/tool"}},
		{name: "package", comp: pkgComp("tool", "apt-get"), status: present, bins: []probe.BinHits{hits("tool", link, "/usr/bin/tool")},
			action: ActionInstall, want: "missing", covered: true, ignored: []string{link}, links: []string{"/usr/local/bin/tool"}},
		{name: "package without a manager", comp: pkgComp("tool", "dnf"), status: present, bins: []probe.BinHits{hits("tool", link, "/usr/bin/tool")},
			action: ActionUnresolvable, want: "missing", covered: true, ignored: []string{link}, links: []string{"/usr/local/bin/tool"}},
		{name: "mise without a lock entry", comp: miseComp("tool"), status: present, bins: []probe.BinHits{hits("tool", link, "/usr/bin/tool")},
			action: ActionInstall, want: "missing", covered: true, ignored: []string{link}, links: []string{"/usr/local/bin/tool"}},
		{name: "locked mise at the same version", comp: miseComp("tool"), status: present, locked: "1.0.0", bins: []probe.BinHits{hits("tool", "/usr/bin/tool"), hits("other", "/usr/local/bin/other -> /sandbox/other", "/usr/bin/other")},
			action: ActionShadow, covered: true, ignored: []string{"/usr/local/bin/other -> /sandbox/other"}, links: []string{"/usr/local/bin/other"}},
		{name: "incompatible script", comp: script(), status: incompatible, bins: []probe.BinHits{hits("tool", link, "/usr/bin/tool")},
			action: ActionInstall, want: "missing", covered: true, ignored: []string{link}, links: []string{"/usr/local/bin/tool"}},
		// The check may run a good copy behind the dangling link, or fail.
		{name: "dangling link before a good copy", comp: script(), status: present, bins: []probe.BinHits{hits("tool", "?"+link, "/usr/bin/tool")},
			action: ActionInstall, want: "missing", covered: true, ignored: []string{link}, links: []string{"/usr/local/bin/tool"}},
		{name: "only a dangling link", comp: script(), status: missing, bins: []probe.BinHits{hits("tool", "?"+link)},
			action: ActionInstall, want: "missing", covered: true, ignored: []string{link}, links: []string{"/usr/local/bin/tool"}},
		{name: "only a dangling link, locked", comp: miseComp("tool"), status: missing, locked: "1.0.0", bins: []probe.BinHits{hits("tool", "?"+link)},
			action: ActionInstall, want: "missing", covered: true, ignored: []string{link}, links: []string{"/usr/local/bin/tool"}},
		{name: "a dangling link elsewhere is no hit", comp: script(), status: present, bins: []probe.BinHits{hits("tool", "?/usr/local/bin/tool -> /gone", "/usr/bin/tool")}, action: ActionSkip},
		{name: "a dangling link behind a good copy", comp: script(), status: present, bins: []probe.BinHits{hits("tool", "?/usr/bin/tool -> /sandbox/bin/tool", "/usr/local/bin/tool")}, action: ActionSkip},
		{name: "a link behind a good copy", comp: script(), status: present, bins: []probe.BinHits{hits("tool", "/usr/local/bin/tool", "/usr/bin/tool -> /sandbox/bin/tool")}, action: ActionSkip},
		// The first hit after the directories under the home are left out.
		{name: "the link follows a hit under the home", comp: script(), status: present, bins: []probe.BinHits{hits("tool", "/sandbox/.venv/bin/tool", link, "/usr/bin/tool")},
			action: ActionInstall, want: "missing", covered: true, ignored: []string{"/sandbox/.venv/bin/tool", link}, links: []string{"/usr/local/bin/tool"}},
		// Image PATH and fallback session PATH give different first hits.
		{name: "the image order alone hits the link", comp: script(), status: present, path: []string{"/bin", "/usr/local/bin"},
			bins:   []probe.BinHits{hits("tool", "/bin/tool -> /sandbox/bin/tool", "/usr/local/bin/tool")},
			action: ActionInstall, want: "missing", covered: true, ignored: []string{"/bin/tool -> /sandbox/bin/tool"}, links: []string{"/bin/tool"}},
		{name: "the session order alone hits the link", comp: script(), status: present, path: []string{"/usr/bin", "/usr/local/bin"},
			bins:   []probe.BinHits{hits("tool", "/usr/bin/tool", link)},
			action: ActionInstall, want: "missing", covered: true, ignored: []string{link}, links: []string{"/usr/local/bin/tool"}},
		{name: "the link lies in a session directory the image PATH lacks", comp: script(), status: present, path: []string{"/usr/bin"},
			bins:   []probe.BinHits{hits("tool", "/usr/bin/tool", "+?"+link)},
			action: ActionInstall, want: "missing", covered: true, ignored: []string{link}, links: []string{"/usr/local/bin/tool"}},
		{name: "a base image directory comes before both", comp: script(), status: present, path: []string{"/opt/x/bin", "/usr/local/bin"},
			bins: []probe.BinHits{hits("tool", "/opt/x/bin/tool", link)}, action: ActionSkip},
		{name: "the mise shims come first in a session", comp: script(), status: present, path: []string{MiseShimsDir, "/usr/local/bin"},
			bins: []probe.BinHits{hits("tool", MiseShimsDir+"/tool", link)}, action: ActionSkip},
		// Names that come from provides only.
		{name: "a linked provided name", comp: provides(script()), status: present,
			bins:   []probe.BinHits{hits("tool", "/usr/bin/tool"), hits("tool-extra", "/usr/local/bin/tool-extra -> /sandbox/x")},
			action: ActionInstall, want: "missing", covered: true, ignored: []string{"/usr/local/bin/tool-extra -> /sandbox/x"}, links: []string{"/usr/local/bin/tool-extra"}},
		{name: "a provided name only under the home", comp: provides(script()), status: present,
			bins: []probe.BinHits{hits("tool", "/usr/bin/tool"), hits("tool-extra", "/sandbox/bin/tool-extra")}, action: ActionSkip},
		{name: "a provided name without a hit", comp: provides(script()), status: present, bins: []probe.BinHits{hits("tool", "/usr/bin/tool"), hits("tool-extra")}, action: ActionSkip},
		// Every link of a covered component goes, also a later one.
		{name: "all links of the binaries", comp: provides(script()), status: present,
			bins:   []probe.BinHits{hits("tool", link, "/usr/bin/tool -> /sandbox/bin/tool"), hits("tool-extra", "/usr/bin/tool-extra", "?/bin/tool-extra -> /sandbox/y")},
			action: ActionInstall, want: "missing", covered: true, ignored: []string{link, "/usr/bin/tool -> /sandbox/bin/tool"}, links: []string{"/bin/tool-extra", "/usr/bin/tool", "/usr/local/bin/tool"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.path == nil {
				tt.path = std
			}
			e, reason := DeltaFor(tt.comp, "latest", probe.CheckResult{Status: tt.status, Version: "1.0.0", Bins: tt.bins},
				DeltaOptions{PackageManager: "apt-get", LockedVersion: tt.locked, Platform: "linux/arm64", OvermountHome: "/sandbox", ImagePath: tt.path})
			assert.Equal(t, tt.action == ActionUnresolvable, reason != "", reason)
			assert.Equal(t, tt.action, e.Action)
			if tt.want == "" {
				tt.want = string(tt.status)
			}
			assert.Equal(t, tt.want, e.Status)
			assert.Equal(t, tt.covered, e.Covered)
			assert.Equal(t, tt.ignored, e.IgnoredPaths)
			assert.Equal(t, tt.links, e.Links)
			// The container target has no workspace mount.
			e, _ = DeltaFor(tt.comp, "latest", probe.CheckResult{Status: present, Version: "1.0.0", Bins: tt.bins}, DeltaOptions{PackageManager: "apt-get", ImagePath: tt.path})
			assert.Equal(t, ActionSkip, e.Action)
			assert.False(t, e.Covered)
		})
	}
}

// linkedInputs are the inputs of a plan for which git is linked into the
// overmount home.
func linkedInputs(t *testing.T, stored map[string]StoredFragment, entries ...string) Inputs {
	t.Helper()
	in := testInputs(t, testManifest(), stored)
	in.Probe.Facts.Path = []string{"/usr/local/bin", "/usr/bin", "/bin"}
	in.Probe.Checks["git"] = probe.CheckResult{ComponentKey: "git", Status: probe.StatusPresent, Version: "2.43.0", Bins: []probe.BinHits{hits("git", entries...)}}
	return in
}

// TestBuildLinkedComponent covers what a plan records for a linked component
// (FR-018, FR-019) and what it says about it.
func TestBuildLinkedComponent(t *testing.T) {
	const link = "/usr/local/bin/git -> /sandbox/bin/git"
	p, err := Build(linkedInputs(t, nil, link, "/usr/bin/git"))
	require.NoError(t, err)
	c := p.Component("git")
	assert.Equal(t, ActionInstall, c.Action)
	assert.Equal(t, []string{"git"}, c.PathBins)
	assert.Equal(t, []string{"/usr/local/bin/git"}, p.Image.RemovedLinks)
	assert.Contains(t, p.Notices, "component git is found through "+link+", so the workspace mounted over the home would provide it; the link is removed and it is provisioned to /usr instead")
	assert.NotContains(t, strings.Join(p.Notices, "\n"), "still comes first on PATH")
	for _, other := range p.Components {
		if other.Key != "git" && other.Key != "go" { // go is hidden in the test probe
			assert.Empty(t, other.PathBins, other.Key)
		}
	}
	data, err := Encode(p)
	require.NoError(t, err)
	loaded, err := Decode(data, "plan.yaml")
	require.NoError(t, err)
	assert.Equal(t, p.Image.RemovedLinks, loaded.Image.RemovedLinks)
	assert.Equal(t, c.PathBins, loaded.Component("git").PathBins)

	t.Run("nothing can install it", func(t *testing.T) {
		in := linkedInputs(t, nil, link, "/usr/bin/git")
		in.Probe.Facts.PackageManager = PackageManagerNone
		p, err := Build(in)
		require.NoError(t, err)
		require.Contains(t, keysOf(p.Blocking()), "git")
		assert.Contains(t, p.Notices, "component git is found through "+link+", so the workspace mounted over the home would provide it; no definition or fragment can provision it, so it is unresolved")
		assert.Empty(t, p.Image.RemovedLinks)
	})
	t.Run("a stored fragment installs it", func(t *testing.T) {
		in := linkedInputs(t, map[string]StoredFragment{"git": {Key: "git", Source: "f", Body: "USER root\nRUN true\nUSER sandbox\n"}}, link)
		in.Probe.Facts.PackageManager = PackageManagerNone
		p, err := Build(in)
		require.NoError(t, err)
		assert.Equal(t, KindFragment, p.Component("git").InstallerKind)
		assert.Equal(t, []string{"git"}, p.Component("git").PathBins)
		assert.Equal(t, []string{"/usr/local/bin/git"}, p.Image.RemovedLinks)
	})
	t.Run("a link that needs quoting", func(t *testing.T) {
		stored := map[string]StoredFragment{"git": {Key: "git", Source: "f", Body: "USER root\nRUN true\nUSER sandbox\n"}}
		in := linkedInputs(t, stored, "/opt/my tools/git -> /sandbox/bin/git", "/usr/bin/git")
		in.Probe.Facts.Path = []string{"/opt/my tools", "/usr/bin"}
		p, err := Build(in)
		require.NoError(t, err)
		require.Contains(t, keysOf(p.Blocking()), "git", "no fragment helps either")
		for _, u := range p.Unresolved {
			if u.Key == "git" {
				assert.Contains(t, u.Reason, "the link /opt/my tools/git leads into the overmount home /sandbox and cannot be removed safely")
			}
		}
		assert.Empty(t, p.Image.RemovedLinks)
	})
	t.Run("mise without a lock entry asks for the lock", func(t *testing.T) {
		in := testInputs(t, testManifest(), nil)
		delete(in.Lock.Tools, "starship")
		in.Probe.Facts.Path = []string{"/usr/local/bin", "/usr/bin"}
		in.Probe.Checks["starship"] = probe.CheckResult{ComponentKey: "starship", Status: probe.StatusPresent, Version: "1.24.0", Bins: []probe.BinHits{hits("starship", "/usr/local/bin/starship -> /sandbox/s", "/usr/bin/starship")}}
		_, err := Build(in)
		var le *LockError
		require.ErrorAs(t, err, &le)
		assert.Contains(t, err.Error(), "sandcast lock")
	})
}

// A component that exists only as a stored fragment is judged by the
// binaries its manifest entry declares.
func TestBuildLinkedFragmentOnlyComponent(t *testing.T) {
	m := testManifest()
	m.Components = append(m.Components, manifest.ComponentRef{Key: "helix", Bins: []string{"hx", "hx-helper"}})
	stored := map[string]StoredFragment{"helix": {Key: "helix", Source: "f", Body: "USER root\nRUN true\nUSER sandbox\n"}}
	in := testInputs(t, m, stored)
	p, err := Build(in)
	require.NoError(t, err, "a probe without a check for it is fine")
	assert.Empty(t, p.Component("helix").PathBins)

	in = testInputs(t, m, stored)
	in.Probe.Facts.Path = []string{"/usr/local/bin", "/usr/bin"}
	in.Probe.Checks["helix"] = probe.CheckResult{ComponentKey: "helix", Status: probe.StatusMissing, Bins: []probe.BinHits{hits("hx"), hits("hx-helper", "?/usr/local/bin/hx-helper -> /sandbox/x")}}
	p, err = Build(in)
	require.NoError(t, err)
	assert.Equal(t, []string{"hx", "hx-helper"}, p.Component("helix").PathBins)
	assert.Equal(t, []string{"/usr/local/bin/hx-helper"}, p.Image.RemovedLinks)
	assert.Contains(t, strings.Join(p.Notices, "\n"), "component helix is found through /usr/local/bin/hx-helper -> /sandbox/x, so the workspace mounted over the home would provide it; the link is removed and it is provisioned to /opt/helix instead")
}

// TestBuildCommunityBaseLayout uses the layout of the community base image:
// python only under the home and as links into it, python3 with a system
// copy behind such a link.
func TestBuildCommunityBaseLayout(t *testing.T) {
	const target = "/sandbox/.uv/python/cpython-3.14.3/bin/python3.14"
	python := miseComp("python")
	python.Installer.Mise.Bins = []string{"python3", "python"}
	e, _ := DeltaFor(python, "latest", probe.CheckResult{Status: probe.StatusPresent, Version: "3.14.3", Bins: []probe.BinHits{
		hits("python3", "/sandbox/.venv/bin/python3 -> "+target, "/usr/local/bin/python3 -> "+target, "/usr/bin/python3 -> /usr/bin/python3.12"),
		hits("python", "/sandbox/.venv/bin/python -> "+target, "/usr/local/bin/python -> "+target),
	}}, DeltaOptions{LockedVersion: "3.14.5", OvermountHome: "/sandbox", ImagePath: []string{"/sandbox/.venv/bin", "/usr/local/bin", "/usr/bin", "/bin"}})
	assert.Equal(t, ActionInstall, e.Action)
	assert.True(t, e.Covered)
	assert.False(t, e.Linked, "python has no copy outside the home")
	assert.Equal(t, []string{"/sandbox/.venv/bin/python", "/usr/local/bin/python -> " + target}, e.IgnoredPaths)
	assert.Equal(t, []string{"/usr/local/bin/python", "/usr/local/bin/python3"}, e.Links)
}

func TestBuildWithoutReadlink(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	in.Probe.Facts.ResolvesLinks = false
	p, err := Build(in)
	require.NoError(t, err)
	want := "workspace-path: image: the base image has no readlink, so links from its PATH into the overmount home /sandbox were not checked"
	assert.Contains(t, p.Notices, want)
	in.Target = manifest.TargetContainer
	p, err = Build(in)
	require.NoError(t, err)
	assert.NotContains(t, p.Notices, want)
}

// TestBuildUsesTheImagePathOrder checks that the plan judges the hits in the
// order of the base image's PATH, also for a component that exists only as a
// stored fragment.
func TestBuildUsesTheImagePathOrder(t *testing.T) {
	in := linkedInputs(t, nil, "?/opt/a/git -> /sandbox/bin/git", "/opt/b/git")
	in.Probe.Facts.Path = []string{"/opt/a", "/opt/b"}
	p, err := Build(in)
	require.NoError(t, err)
	assert.Equal(t, ActionInstall, p.Component("git").Action)
	assert.Equal(t, []string{"/opt/a/git"}, p.Image.RemovedLinks)

	m := testManifest()
	m.Components = append(m.Components, manifest.ComponentRef{Key: "helix", Bins: []string{"hx"}})
	in = testInputs(t, m, map[string]StoredFragment{"helix": {Key: "helix", Source: "f", Body: "USER root\nRUN true\nUSER sandbox\n"}})
	helix := func(dir string) *Plan {
		in.Probe.Facts.Path = []string{dir, "/opt/b"}
		in.Probe.Checks["helix"] = probe.CheckResult{ComponentKey: "helix", Status: probe.StatusPresent, Bins: []probe.BinHits{hits("hx", "?"+dir+"/hx -> /sandbox/bin/hx", "/opt/b/hx")}}
		p, err := Build(in)
		require.NoError(t, err)
		return p
	}
	assert.Equal(t, []string{"/opt/a/hx"}, helix("/opt/a").Image.RemovedLinks)
	p = helix("/opt/my tools")
	assert.Contains(t, keysOf(p.Blocking()), "helix", "a link that needs quoting cannot be removed")
	assert.Empty(t, p.Image.RemovedLinks)
}

// A link that leads through the overmount home is one into it, wherever it
// ends: the workspace supplies the step in the home, as in a virtual
// environment whose python links to the system one.
func TestDeltaForLinksThroughTheHome(t *testing.T) {
	c := &component.Component{Key: "tool", Installer: component.Installer{Script: &component.ScriptInstaller{Run: "true"}}, Check: component.Check{Command: "tool"}}
	const link, step = "/usr/local/bin/tool", "/sandbox/.venv/bin/tool"
	via := hits("tool", link+" -> /usr/bin/real", "/usr/bin/tool")
	via.Via = [][]string{{step}, nil}
	dangling := hits("tool", "/usr/bin/tool")
	dangling.Dangling = []probe.Link{{Path: link, Target: "/gone", Via: []string{"/opt/x", step}}}
	session := hits("tool", "/usr/bin/tool")
	session.Session = []probe.Link{{Path: link, Target: "/usr/bin/real", Via: []string{step}}}
	for name, b := range map[string]probe.BinHits{"on PATH": via, "dangling": dangling, "session": session} {
		imagePath := []string{"/usr/local/bin", "/usr/bin"}
		if name == "session" {
			imagePath = imagePath[1:]
		}
		e, reason := DeltaFor(c, "latest", probe.CheckResult{Status: probe.StatusPresent, Version: "1.0.0", Bins: []probe.BinHits{b}}, DeltaOptions{OvermountHome: "/sandbox", ImagePath: imagePath})
		assert.Empty(t, reason, name)
		assert.Equal(t, ActionInstall, e.Action, name)
		assert.Equal(t, []string{link}, e.Links, name)
		assert.Equal(t, []string{link + " -> " + step}, e.IgnoredPaths, name)
	}
	via.Via = [][]string{{"/opt/step"}, nil}
	e, _ := DeltaFor(c, "latest", probe.CheckResult{Status: probe.StatusPresent, Version: "1.0.0", Bins: []probe.BinHits{via}}, DeltaOptions{OvermountHome: "/sandbox", ImagePath: []string{"/usr/local/bin", "/usr/bin"}})
	assert.Equal(t, ActionSkip, e.Action, "a chain outside the home is fine")
}
