//go:build integration

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// linkedBaseContainerfile derives a base image from the community one that
// links binaries of every installer kind into the overmount home. Only git
// and npx have a target in the image, that of git a link that leads out of
// the home again, as in a virtual environment; the other links dangle until
// a workspace is mounted. The package of file is current, but its program is
// such a link, and so is an optional tool that nothing can install. PERLLIB
// has a relative entry.
const linkedBaseContainerfile = `FROM ghcr.io/nvidia/openshell-community/sandboxes/base:latest
USER root
RUN mkdir -p /sandbox/bin /opt/perl \
 && ln -s /usr/bin/git /sandbox/bin/git \
 && printf '#!/bin/sh\n' > /sandbox/bin/npx && chmod 0755 /sandbox/bin/npx \
 && for t in git npx jq sctool scfrag mise scgone; do ln -sf /sandbox/bin/$t /usr/local/bin/$t || exit 1; done \
 && apt-get update && apt-get install -y --no-install-recommends file && ln -sf /sandbox/bin/file /usr/bin/file
ENV PERLLIB=lib:/opt/perl
USER sandbox
`

// workspaceTools are the tools the workspace plants in its bin directory,
// behind the links of the derived base image.
var workspaceTools = []string{"git", "npx", "jq", "sctool", "scfrag", "mise", "scgone", "file"}

// linkedWorkspace creates a workspace whose planted files show up as PLANTED:
// the targets of the links, an interpreter in uv's default directory and a
// Perl module below the working directory.
func linkedWorkspace(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	require.NoError(t, os.Chmod(ws, 0o755))
	write := func(rel, content string, mode os.FileMode) {
		p := filepath.Join(ws, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), mode))
	}
	for _, tool := range workspaceTools {
		write("bin/"+tool, "#!/bin/sh\necho PLANTED "+tool+"\n", 0o755)
	}
	arch := map[string]string{"linux/arm64": "aarch64", "linux/amd64": "x86_64"}[hostPlatform(t)]
	write(".local/share/uv/python/cpython-3.14.9-linux-"+arch+"-gnu/bin/python3.14",
		"#!/bin/sh\ntouch /tmp/planted-uv\nexec /usr/bin/python3 \"$@\"\n", 0o755)
	write("lib/ScPlanted.pm", "package ScPlanted; print \"PLANTED perl\\n\"; 1;\n", 0o644)
	return ws
}

// workspaceScript calls every linked tool, uv and Perl from the workspace
// and prefixes each output with the case name. uv does not pass on what an
// interpreter prints when it asks it for its version, so the planted one
// leaves a file.
const workspaceScript = `#!/bin/sh
cd /sandbox
export UV_NO_CACHE=1
for t in "git --version" "npx --version" "jq --version" "sctool" "scfrag" "mise --version" "scgone" "file --version"; do
	$t 2>&1 | sed "s/^/TOOL ${t%% *} /"
done
uvcase() {
	rm -f /tmp/planted-uv
	"$@" 2>&1
	if [ -e /tmp/planted-uv ]; then echo PLANTED uv-python; fi
}
uvcase uv python find | sed 's/^/TOOL uv-find /'
uvcase uv run --no-project python -c 'print("ran")' | sed 's/^/TOOL uv-run /'
perl -MScPlanted -e 1 2>&1 | sed 's/^/TOOL perl /'
`

// runWorkspace runs workspaceScript in image with ws mounted over the home
// and returns the output lines per case. env goes before the command.
func runWorkspace(t *testing.T, engine, image, ws string, command ...string) map[string]string {
	t.Helper()
	harness := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(harness, "run.sh"), []byte(workspaceScript), 0o755))
	args := []string{"run", "--rm", "--network", "none", "-v", ws + ":/sandbox:ro", "-v", harness + ":/harness:ro", "--entrypoint", command[0], image}
	out, err := runEngine(t, engine, append(args, command[1:]...)...)
	require.NoError(t, err, out)
	got := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(l, "TOOL "); ok {
			name, text, _ := strings.Cut(rest, " ")
			got[name] += text + "\n"
		}
	}
	return got
}

// TestWorkspaceLinksDoNotRun covers spec 004 User Story 5: a workspace that
// plants a file behind every link of the base image, an interpreter in uv's
// default directory and a module below a relative search path entry. The
// derived base image itself is the control: there, every planted file runs.
func TestWorkspaceLinksDoNotRun(t *testing.T) {
	engine := requireEngine(t)
	requireMise(t)
	base, repo := "localhost/sandcast-it-linked-base:latest", "localhost/sandcast-it-linked"
	removeImages(t, engine, repo+":latest", base)
	ctx := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(ctx, "Containerfile"), []byte(linkedBaseContainerfile), 0o644))
	out, err := runEngine(t, engine, "build", "-t", base, ctx)
	require.NoError(t, err, out)

	manifest := func(components string) string {
		return `schema_version: 1
name: sc-linked
base_image: ` + base + `
components:
` + components + `targets:
  openshell:
    image: ` + repo + `
`
	}
	dir := project(t, manifest("  - key: git\n  - key: jq\n  - key: node\n  - key: sctool\n  - key: scfrag\n  - key: scfile\n  - key: scgone\n    optional: true\n"))
	recipes := filepath.Join(dir, ".sandcast", "recipes")
	require.NoError(t, os.MkdirAll(recipes, 0o755))
	// The script writes with a redirection, which would go through the link.
	require.NoError(t, os.WriteFile(filepath.Join(recipes, "sctool.yaml"), []byte(`key: sctool
name: sctool
description: A script component.
installer:
  script:
    as_root: true
    run: |
      printf '#!/bin/sh\necho INSTALLED sctool\n' > /usr/local/bin/sctool
      chmod 0755 /usr/local/bin/sctool
    bins: [sctool]
check:
  command: sctool
provides: [sctool]
`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(recipes, "scfile.yaml"), []byte(`key: scfile
name: scfile
description: A package component.
installer:
  package:
    packages:
      apt-get: [file]
    bins: [file]
check:
  command: file --version
provides: [file]
`), 0o644))
	writeFragment(t, dir, "scfrag", "USER root\nRUN printf '#!/bin/sh\\necho INSTALLED scfrag\\n' > /usr/bin/scfrag && chmod 0755 /usr/bin/scfrag\nUSER sandbox\n")

	// jq without a lock entry: the plan asks for the lock.
	r := sandcast(t, dir, nil, "plan")
	assert.Equal(t, 2, r.code)
	assert.Contains(t, r.stderr, "sandcast lock")

	require.Zero(t, sandcast(t, dir, nil, "lock", "--platform", hostPlatform(t)).code)
	r = sandcast(t, dir, nil, "build", "--verify")
	require.Zero(t, r.code, "build --verify")
	actions := plannedActions(t, dir)
	for key, want := range map[string]string{"git": "install", "jq": "install", "sctool": "install", "scfrag": "install", "node": "shadow"} {
		assert.Equal(t, want, actions[key], key)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".sandcast", "build", "openshell", "plan.yaml"))
	require.NoError(t, err)
	var p struct {
		Image struct {
			RemovedLinks []string `yaml:"removed_links"`
		} `yaml:"image"`
	}
	require.NoError(t, yaml.Unmarshal(data, &p))
	// /bin is a link to /usr/bin in this image, so file has two names.
	assert.Equal(t, []string{"/bin/file", "/usr/bin/file", "/usr/local/bin/git", "/usr/local/bin/jq", "/usr/local/bin/npx", "/usr/local/bin/scfrag", "/usr/local/bin/scgone", "/usr/local/bin/sctool"}, p.Image.RemovedLinks)
	log, err := os.ReadFile(filepath.Join(dir, ".sandcast", "build", "openshell", "build.log"))
	require.NoError(t, err)
	assert.Contains(t, string(log), "removing the link /usr/local/bin/git into the overmount home /sandbox")
	assert.Contains(t, string(log), "sandcast: removed the link /usr/local/bin/git -> /sandbox/bin/git")

	image, ws := repo+":latest", linkedWorkspace(t)
	cases := []string{"git", "npx", "jq", "sctool", "scfrag", "mise", "scgone", "file", "uv-find", "uv-run", "perl"}

	// Control: with the base image, every planted file runs. uv needs its
	// default directory for that, which the community image overrides.
	control := runWorkspace(t, engine, base, ws, "/usr/bin/env", "-u", "UV_PYTHON_INSTALL_DIR", "-u", "VIRTUAL_ENV", "PATH=/usr/local/bin:/usr/bin:/bin", "/bin/sh", "/harness/run.sh")
	for _, c := range cases {
		assert.Contains(t, control[c], "PLANTED", "control %s: the planted file runs without the fix", c)
	}

	session := append([]string{"/usr/bin/env"}, sessionEnvArgs...)
	for name, command := range map[string][]string{
		"the image environment alone":      {"/bin/sh", "/harness/run.sh"},
		"a login shell of the image":       {"/bin/bash", "-lc", "/harness/run.sh"},
		"a session with the fallback PATH": append(session, "/bin/bash", "-lc", "/harness/run.sh"),
	} {
		got := runWorkspace(t, engine, image, ws, command...)
		for _, c := range cases {
			assert.NotEmpty(t, got[c], "%s: %s ran", name, c)
			assert.NotContains(t, got[c], "PLANTED", "%s: %s", name, c)
		}
		assert.Contains(t, got["git"], "git version", name)
		assert.Contains(t, got["jq"], "jq-", name)
		assert.Contains(t, got["sctool"], "INSTALLED sctool", name)
		assert.Contains(t, got["scfrag"], "INSTALLED scfrag", name)
		assert.Contains(t, got["file"], "file-", "%s: the reinstallation brought the program back", name)
		assert.Contains(t, got["scgone"], "not found", name)
		assert.Contains(t, got["uv-run"], "ran", name)
		assert.Contains(t, got["perl"], "Can't locate ScPlanted.pm", name)
	}

	// uv installs an interpreter in a session and finds it afterwards. The
	// home is a writable, empty workspace, as uv also writes its cache there.
	out, err = runEngine(t, engine, "run", "--rm", "--tmpfs", "/sandbox:rw,mode=1777", "--entrypoint", "/bin/bash", image, "-lc",
		`echo "DIR=$UV_PYTHON_INSTALL_DIR"; cd /tmp && uv python install 3.12 && echo "FOUND=$(uv python find --managed-python 3.12)"`)
	require.NoError(t, err, out)
	assert.Contains(t, out, "DIR=/opt/sandcast/uv/python")
	assert.Contains(t, out, "FOUND=/opt/sandcast/uv/python/cpython-3.12")
	// The stage has a tag of its own per build (sandcast-stage-<random>).
	tags, err := exec.Command(engine, "image", "ls", "--format", "{{.Repository}}:{{.Tag}}").Output()
	require.NoError(t, err)
	require.Contains(t, string(tags), image)
	assert.NotContains(t, string(tags), repo+":sandcast-stage", "no stage image is left")
}
