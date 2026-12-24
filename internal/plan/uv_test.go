package plan

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	comp "github.com/rhuss/sandcast/internal/component"
	"github.com/rhuss/sandcast/internal/manifest"
	"github.com/rhuss/sandcast/internal/probe"
)

// TestBuildUVPythonDir covers FR-020: which value uv's Python directory gets,
// and that it reaches the image environment, the session script and the
// policy.
func TestBuildUVPythonDir(t *testing.T) {
	base := func(v string) func(in *Inputs) {
		return func(in *Inputs) {
			in.Probe.Facts.Env = append(in.Probe.Facts.Env, probe.EnvVar{Name: UVPythonDirVar, Value: v})
		}
	}
	harness := func(v string) func(in *Inputs) {
		return func(in *Inputs) {
			in.Harnesses = append(in.Harnesses, Harness{Name: "h", Env: []EnvVar{{Name: UVPythonDirVar, Value: v}}})
		}
	}
	component := func(v string) func(in *Inputs) {
		return func(in *Inputs) {
			for _, w := range in.Wanted {
				if w.Key == "go" {
					w.Def.Image.Env[UVPythonDirVar] = v
				}
			}
		}
	}
	tests := []struct {
		name    string
		prep    []func(in *Inputs)
		want    string
		notice  string
		wantErr string
	}{
		{name: "no value", want: UVPythonDir},
		{name: "a value in the home", prep: []func(*Inputs){base("/sandbox/.uv/python")}, want: UVPythonDir,
			notice: "workspace-path: image: base image variable UV_PYTHON_INSTALL_DIR=/sandbox/.uv/python points under the overmount home /sandbox and is replaced by /opt/sandcast/uv/python, so uv never uses an interpreter of the mounted workspace"},
		{name: "a relative value", prep: []func(*Inputs){base(".uv")}, want: UVPythonDir,
			notice: "workspace-path: image: base image variable UV_PYTHON_INSTALL_DIR=.uv is not an absolute path and is replaced by /opt/sandcast/uv/python, so uv never uses an interpreter of the mounted workspace"},
		{name: "a base image value outside the home", prep: []func(*Inputs){base("/opt/pythons")}, want: "/opt/pythons"},
		{name: "a trailing slash", prep: []func(*Inputs){base("/opt/pythons/")}, want: "/opt/pythons/"},
		{name: "characters that need quoting", prep: []func(*Inputs){base("/opt/my pythons@3+/x")}, want: "/opt/my pythons@3+/x"},
		{name: "a way into the home", prep: []func(*Inputs){base("/opt/../sandbox//py")}, want: UVPythonDir,
			notice: "workspace-path: image: base image variable UV_PYTHON_INSTALL_DIR=/opt/../sandbox//py points under the overmount home /sandbox and is replaced by /opt/sandcast/uv/python, so uv never uses an interpreter of the mounted workspace"},
		{name: "a component value with a trailing slash", prep: []func(*Inputs){component("/opt/go/py/")}, want: "/opt/go/py/"},
		{name: "a relative component value", prep: []func(*Inputs){component("py")}, wantErr: "image env UV_PYTHON_INSTALL_DIR=py is not an absolute path"},
		{name: "a harness value wins over the base image", prep: []func(*Inputs){base("/opt/pythons"), harness("/opt/h")}, want: "/opt/h"},
		{name: "a component value wins over a harness", prep: []func(*Inputs){harness("/opt/h"), component("/opt/go/py")}, want: "/opt/go/py"},
		{name: "a component names the default directory", prep: []func(*Inputs){component(UVPythonDir)}, want: UVPythonDir},
		{name: "a harness names the default directory", prep: []func(*Inputs){harness(UVPythonDir + "/")}, want: UVPythonDir + "/"},
		{name: "a component value in the home", prep: []func(*Inputs){component("/sandbox/py")}, wantErr: "image env UV_PYTHON_INSTALL_DIR=/sandbox/py points under the overmount home /sandbox"},
		{name: "a harness value in the home", prep: []func(*Inputs){harness("/sandbox/py")}, wantErr: "image env UV_PYTHON_INSTALL_DIR=/sandbox/py points under the overmount home /sandbox"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := testInputs(t, testManifest(), nil)
			for _, f := range tt.prep {
				f(&in)
			}
			p, err := Build(in)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, envMap(p.Image.Env)[UVPythonDirVar])
			assert.NotContains(t, p.Image.Cleared, UVPythonDirVar)
			script := SessionEnvScriptFor(p)
			assert.Contains(t, script, "export UV_PYTHON_INSTALL_DIR='"+tt.want+"'\n", "the session script exports whichever value wins")
			assert.NotContains(t, script, "unset UV_PYTHON_INSTALL_DIR")
			def := strings.TrimSuffix(tt.want, "/") == UVPythonDir
			assert.Equal(t, def, strings.Contains(p.Policy, "    - "+UVDir+"\n"), "the default directory is read-write in the policy")
			found := false
			for _, d := range p.Image.Dirs {
				found = found || d == Dir{Path: UVPythonDir, Owner: "user"}
			}
			assert.Equal(t, def, found, "the default directory exists and belongs to the final user")
			joined := strings.Join(p.Notices, "\n")
			if tt.notice == "" {
				assert.NotContains(t, joined, UVPythonDirVar)
			} else {
				assert.Contains(t, p.Notices, tt.notice)
			}
		})
	}
	// The final user owns the directory, whatever a component declares.
	in := testInputs(t, testManifest(), nil)
	component(UVPythonDir)(&in)
	for _, w := range in.Wanted {
		if w.Key == "go" {
			w.Def.Image.Dirs = append(w.Def.Image.Dirs, comp.Dir{Path: UVPythonDir, Owner: "root"})
		}
	}
	p, err := Build(in)
	require.NoError(t, err)
	assert.Contains(t, p.Image.Dirs, Dir{Path: UVPythonDir, Owner: "user"})
	assert.NotContains(t, p.Image.Dirs, Dir{Path: UVPythonDir, Owner: "root"})

	in = testInputs(t, testManifest(), nil)
	in.Target = manifest.TargetContainer
	base("/sandbox/.uv/python")(&in)
	p, err = Build(in)
	require.NoError(t, err)
	assert.NotContains(t, envMap(p.Image.Env), UVPythonDirVar, "the container target keeps the base image value")
}
