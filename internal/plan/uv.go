package plan

import (
	"fmt"
	"path"
	"slices"

	"github.com/rhuss/sandcast/internal/component"
)

// uv looks for the Python interpreters it manages in one directory, by
// default $HOME/.local/share/uv/python, which lies in the mounted workspace.
// A project could plant an interpreter there that "uv run" then executes
// (#23). Every OpenShell image therefore sets the directory, whether or not
// uv is a component: the base image may bring uv, and a user can install it
// later.
const (
	// UVPythonDirVar names the directory.
	UVPythonDirVar = "UV_PYTHON_INSTALL_DIR"
	// UVDir is read-write in the image policy, so "uv python install" works
	// in a session.
	UVDir = RelocationPrefix + "/uv"
	// UVPythonDir is the default value. It belongs to the final user.
	UVPythonDir = UVDir + "/python"
)

// absPath reports whether uv can use value as a directory. uv takes it as it
// is, and every generated file quotes it, so only a control character, which
// no generated file can hold, is refused besides a relative path.
func absPath(value string) bool { return path.IsAbs(value) && !component.HasControl(value) }

// setUVPythonDir sets UVPythonDirVar in the image environment (spec 004
// FR-020). The value of a component or a harness, which setup holds already,
// wins; the overmount guard refuses one in the overmount home. Then comes an
// absolute base image value outside the home, and last UVPythonDir. When the
// result is UVPythonDir, whoever set it, the directory is created and own
// tells the caller to make it writable in the policy. It runs before clearImageEnv, which would clear a
// base image value in the home and make sessions unset the variable. The
// returned notice names a base image value that was replaced.
func setUVPythonDir(setup *ImageSetup, baseEnv []EnvVar, overmount string) (own bool, notice string) {
	if overmount == "" {
		return false, ""
	}
	env := envMap(setup.Env)
	if set := env[UVPythonDirVar]; set != "" {
		return ownUVPythonDir(setup, set), ""
	}
	base := envMap(baseEnv)[UVPythonDirVar]
	value := base
	switch {
	case base == "":
		value = UVPythonDir
	case !absPath(base), UnderOvermount(overmount, path.Clean(base)):
		value = UVPythonDir
		why := "is not an absolute path"
		if UnderOvermount(overmount, path.Clean(base)) {
			why = "points under the overmount home " + overmount
		}
		notice = Notice(NoticeWorkspacePath, NoticeSubjectImage, fmt.Sprintf(
			"base image variable %s=%s %s and is replaced by %s, so uv never uses an interpreter of the mounted workspace",
			UVPythonDirVar, base, why, value))
	}
	env[UVPythonDirVar] = value
	setup.Env = sortedEnv(env)
	return ownUVPythonDir(setup, value), notice
}

// ownUVPythonDir adds UVPythonDir to the directories of the image, owned by
// the final user whatever a component declares, when value names it, and
// reports whether it does.
func ownUVPythonDir(setup *ImageSetup, value string) bool {
	if path.Clean(value) != UVPythonDir {
		return false
	}
	dirs := slices.DeleteFunc(slices.Clone(setup.Dirs), func(d Dir) bool { return path.Clean(d.Path) == UVPythonDir })
	setup.Dirs = sortedDirs(append(dirs, Dir{Path: UVPythonDir, Owner: "user"}))
	return true
}
