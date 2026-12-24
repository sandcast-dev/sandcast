package build

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"text/template"

	"github.com/rhuss/sandcast/internal/plan"
	"github.com/rhuss/sandcast/internal/shell"
)

// The build keeps the tools of an OpenShell image out of the mounted
// workspace in two steps (spec 004 FR-019, FR-024): the 05-links section
// removes the links into the overmount home that the plan lists, and the
// resolve phase checks in the finished stage that no lookup of a component's
// binary leads there any more.

var linksTemplate = template.Must(template.New("05-links").Parse(`# 05-links: links into the overmount home {{.Home}} that would win over the installed tools
USER root
RUN <<'SANDCAST_EOF'
set -eu
{{.Script}}SANDCAST_EOF
`))

// linksSection renders the 05-links section, "" when the plan removes no
// link. It comes directly after FROM, because an installer that writes
// through a link would put its file into the overmount home, and runs as
// root, because the base image user may not write to /usr/local/bin.
func linksSection(p *plan.Plan) (string, error) {
	home := plan.OvermountPrefix(p)
	if home == "" || len(p.Image.RemovedLinks) == 0 {
		return "", nil
	}
	// The plan holds no other paths; the guard keeps the heredoc intact
	// whatever produced it.
	for _, l := range p.Image.RemovedLinks {
		if !plan.PlainPath(l) {
			return "", fmt.Errorf("the link %q cannot be removed: it is no absolute path of plain characters", l)
		}
	}
	return execTemplate(linksTemplate, map[string]any{"Home": home, "Script": linksScript(home, p.Image.RemovedLinks)})
}

// linksScript removes each of links that is still a link into home, and
// never a file, a link to another place or anything in the home itself: the
// base image may have changed since the probe only in a layer cache, but the
// script runs as root. It judges all of them before it removes the first,
// because one can lead into the home through another. It prints one line per
// path to stderr, which build.log records.
func linksScript(home string, links []string) string {
	quoted := make([]string, len(links))
	for i, l := range links {
		quoted[i] = shell.Quote(l)
	}
	return shell.FollowLinks + "home=" + shell.Quote(home) + `
_sethome "$home"
set --
for link in ` + strings.Join(quoted, " ") + `; do
	if [ ! -L "$link" ]; then echo "sandcast: kept $link, it is no link" >&2; continue; fi
	dir=$(_follow "${link%/*}") || dir=
	if _inhome "$dir"; then echo "sandcast: kept $link, its directory lies in $home" >&2; continue; fi
	target=$(_follow "$link") || target=
	if _inhome "$target"; then
		set -- "$@" "$link" "$target"
	else
		echo "sandcast: kept $link, it no longer leads into $home" >&2
	fi
done
while [ $# -gt 0 ]; do
	rm -f "$1"
	echo "sandcast: removed the link $1 -> $2" >&2
	shift 2
done
`
}

// logRemovedLinks writes the planned removals to the log before pass 1,
// because a cached layer does not print its output again.
func (r *run) logRemovedLinks() {
	home := plan.OvermountPrefix(r.Plan)
	if home == "" {
		return
	}
	for _, l := range r.Plan.Image.RemovedLinks {
		_, _ = fmt.Fprintf(r.Log, "removing the link %s into the overmount home %s\n", l, home)
	}
}

// StagePaths is what pathScript finds in the finished stage image.
type StagePaths struct {
	Hits []PathHit
	Env  []EnvPath
}

// PathHit is the first hit of a binary in one lookup order.
type PathHit struct {
	Component string `json:"component"`
	Bin       string `json:"bin"`
	// Order is one of the order names below.
	Order string `json:"order"`
	Path  string `json:"path"`
	// Target is what Path leads to, or the first place in the overmount home
	// on the way there. It is "" when the image cannot resolve links.
	Target string `json:"target"`
	// Home is set when Target lies in the overmount home.
	Home bool `json:"home,omitempty"`
	// Dir is set when not the binary but its PATH directory, a link into the
	// home, comes before the first hit.
	Dir string `json:"dir,omitempty"`
}

// EnvPath is an environment variable of the finished stage image: PATH with
// its whole value, or another one that names a place in the workspace.
type EnvPath struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Target is the place in the overmount home that Value leads to, "" for
	// PATH and for a relative path.
	Target string `json:"target"`
}

// The types of the JSON lines pathScript prints.
const (
	linePath = "path"
	lineEnv  = "env"
)

// The lookup orders: the image PATH, the PATH of a session that starts with
// the bare fallback (plan.SessionLookupPathFor), and the directories for
// administration tools, which count when a binary is on neither (nft and ip
// live there).
const (
	orderImage   = "image"
	orderSession = "session"
	orderSbin    = "sbin"
)

// sbinDirs are the directories of orderSbin. Each is searched for itself, so
// that a link into the home in one does not hide a copy in the other.
var sbinDirs = []string{"/usr/sbin", "/sbin"}

// pathHelper prints the first hit of a binary in a list of directories as
// one JSON line. A directory under the overmount home is left out, as the
// image PATH and the session PATH leave it out; checkPaths refuses an image
// PATH that names one all the same. A link into the home counts although
// nothing is there, because the workspace can supply it. So does a directory
// that leads into the home in front of the first hit; without a hit behind
// it, it changes nothing (FR-018).
const pathHelper = `_line() {
  _h=; if _inhome "$5"; then _h=',"home":true'; fi
  if [ -n "$6" ]; then _h=$_h',"dir":"'$(_jsafe "$6")'"'; fi
  printf '{"type":"` + linePath + `","component":"%s","bin":"%s","order":"%s","path":"%s","target":"%s"%s}\n' "$(_jsafe "$1")" "$(_jsafe "$2")" "$3" "$(_jsafe "$4")" "$(_jsafe "$5")" "$_h"
}
_first() {
  _oifs=$IFS; IFS=:; set -f; _ld= _lt=
  for _d in $4; do
    case $_d in '' | [!/]* | "$_fhome" | "$_fhome"/*) continue ;; esac
    _f=$_d/$2
    IFS=$_oifs
    if ! _hit "$_f"; then
      if [ -z "$_ld" ]; then
        _to=$(_follow "$_d") || _to=
        if _inhome "$_to"; then _ld=$_d _lt=$_to/$2; fi
      fi
      IFS=:
      continue
    fi
    _to=$(_follow "$_f") || _to=
    IFS=:
    if [ -n "$_dl" ] && ! _inhome "$_to"; then continue; fi
    if [ -n "$_ld" ]; then _f=$_ld/$2 _to=$_lt; fi
    _line "$1" "$2" "$3" "$_f" "$_to" "$_ld"
    break
  done
  set +f; IFS=$_oifs
}
_envline() {
  printf '{"type":"` + lineEnv + `","name":"%s","value":"%s","target":"%s"}\n' "$1" "$(_jsafe "$2")" "$(_jsafe "$3")"
}
_env() {
  case $2 in
  /*)
    _to=$(_follow "$2") || _to=
    if _inhome "$_to"; then _envline "$1" "$2" "$_to"; fi
    ;;
  *) _envline "$1" "$2" "" ;;
  esac
}
`

// pathScript is the part of the resolve script that finds the first hits of
// every binary of every component, and prints PATH and a directory of uv in
// the workspace from the image environment, because a stored fragment can set
// both after the plan did. It is "" for the container target.
func pathScript(p *plan.Plan) string {
	home := plan.OvermountPrefix(p)
	if home == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString(shell.FollowLinks + pathHelper)
	fmt.Fprintf(&b, "_sethome %s\n_session=%s\n_envline PATH \"$PATH\" ''\n", shell.Quote(home), shell.Quote(strings.Join(plan.SessionLookupPathFor(p), ":")))
	// Sessions get the value of the plan from the session script, a process
	// with the image environment the one of the finished image.
	for _, e := range p.Image.Env {
		if e.Name == plan.UVPythonDirVar {
			fmt.Fprintf(&b, "_env %[1]s %[2]s\n_env %[1]s \"${%[1]s-}\"\n", e.Name, shell.Quote(e.Value))
		}
	}
	for _, c := range lookupsOf(p) {
		for _, bin := range c.bins {
			key, name := shell.Quote(c.key), shell.Quote(bin)
			fmt.Fprintf(&b, "_first %[1]s %[2]s %[3]s \"$PATH\"\n_first %[1]s %[2]s %[4]s \"$_session\"\n", key, name, orderImage, orderSession)
			if slices.Contains(c.required, bin) {
				for _, d := range sbinDirs {
					fmt.Fprintf(&b, "_first %s %s %s %s\n", key, name, orderSbin, d)
				}
			}
		}
	}
	return b.String()
}

// lookup is a component whose names the check looks up.
type lookup struct {
	key  string
	bins []string
	// required are the names that need a hit, the primary binary first.
	required []string
}

// lookupsOf returns the components of the plan and the optional ones that
// stay unresolved. Of the latter nothing has to be there, but what a lookup
// finds must not come from the workspace.
func lookupsOf(p *plan.Plan) []lookup {
	var out []lookup
	for _, c := range p.Components {
		out = append(out, lookup{key: c.Key, bins: slices.Concat(c.Bins, c.Provides), required: c.PathBins})
	}
	for _, u := range p.Unresolved {
		if len(u.PathBins) > 0 {
			out = append(out, lookup{key: u.Key, bins: u.PathBins})
		}
	}
	return out
}

// checkPaths judges what pathScript found after the installation. It fails
// when a binary of any component, a PATH directory in front of one, an entry
// of the image PATH or uv's directory leads into the overmount home, or when
// the primary binary of a component whose copy was hidden or linked (PathBins)
// has no hit at all. For another binary of such a component without a hit it
// returns a notice. A copy in an sbin directory counts only while it does not
// lead into the home.
func checkPaths(p *plan.Plan, paths StagePaths) ([]string, error) {
	home := plan.OvermountPrefix(p)
	if home == "" {
		return nil, nil
	}
	var notices []string
	problems := envProblems(home, paths.Env)
	// behind names the binaries behind each linked PATH directory.
	behind := map[string][]string{}
	targets := map[string]string{}
	for _, c := range lookupsOf(p) {
		for _, bin := range c.bins {
			found := false
			var inside *PathHit
			for i, h := range paths.Hits {
				if h.Component != c.key || h.Bin != bin || h.Order == orderSbin && h.Home {
					continue
				}
				found = true
				switch {
				case h.Dir != "":
					if name := bin + " of " + c.key; !slices.Contains(behind[h.Dir], name) {
						behind[h.Dir] = append(behind[h.Dir], name)
					}
					targets[h.Dir] = path.Dir(h.Target)
				case h.Home && inside == nil:
					inside = &paths.Hits[i]
				}
			}
			switch {
			case inside != nil:
				problems = append(problems, fmt.Errorf("component %s: %s leads into the overmount home %s after the installation (%s -> %s), so the mounted workspace would provide it",
					c.key, bin, home, inside.Path, inside.Target))
			case found || !slices.Contains(c.required, bin):
			case bin == c.required[0]:
				problems = append(problems, fmt.Errorf("component %s: %s is not on the PATH after the installation, and the workspace hides the copy of the base image", c.key, bin))
			default:
				notices = append(notices, plan.Notice(plan.NoticeWorkspacePath, c.key, bin+" is not on the PATH after the installation"))
			}
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(behind)) {
		problems = append(problems, fmt.Errorf("the PATH directory %s leads into the overmount home %s (%s) and comes before %s, so the mounted workspace could provide them; use a base image without this directory in its PATH",
			dir, home, targets[dir], strings.Join(behind[dir], ", ")))
	}
	return notices, errors.Join(problems...)
}

// envProblems reports the environment variables of the finished image that
// name a place in the workspace, each value once.
func envProblems(home string, env []EnvPath) []error {
	var problems []error
	for i, e := range env {
		if slices.Contains(env[:i], e) {
			continue
		}
		if e.Name == "PATH" {
			for _, entry := range plan.WorkspacePathEntries(e.Value, home) {
				where := "lies in the overmount home " + home
				if !path.IsAbs(entry) {
					where = "resolves from the working directory, the mounted workspace"
				}
				problems = append(problems, fmt.Errorf("the entry %s of the image PATH %s %s, so a process with the image environment would run programs of the workspace; a stored fragment must not add it", entry, e.Value, where))
			}
			continue
		}
		where := fmt.Sprintf("leads into the overmount home %s (%s)", home, e.Target)
		switch {
		case e.Value == "":
			where = "is empty in the finished image and stands for a directory in the home"
		case e.Target == "":
			where = "is not an absolute path and resolves in the mounted workspace"
		}
		problems = append(problems, fmt.Errorf("%s=%s %s, so uv would run an interpreter of the mounted workspace", e.Name, e.Value, where))
	}
	return problems
}
