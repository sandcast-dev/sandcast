package build

import (
	"errors"
	"fmt"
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
	return execTemplate(linksTemplate, map[string]any{"Home": home, "Script": linksScript(home, p.Image.RemovedLinks)})
}

// linksScript removes each of links that is still a link into home, and
// never a file, a link to another place or anything in the home itself: the
// base image may have changed since the probe only in a layer cache, but the
// script runs as root. It prints one line per path to stderr, which
// build.log records.
func linksScript(home string, links []string) string {
	quoted := make([]string, len(links))
	for i, l := range links {
		quoted[i] = shell.Quote(l)
	}
	return shell.FollowLinks + "home=" + shell.Quote(home) + `
for link in ` + strings.Join(quoted, " ") + `; do
	if [ ! -L "$link" ]; then echo "sandcast: kept $link, it is no link" >&2; continue; fi
	dir=$(_follow "${link%/*}") || dir=
	case $dir in "$home" | "$home"/*) echo "sandcast: kept $link, its directory lies in $home" >&2; continue ;; esac
	target=$(_follow "$link") || target=
	case $target in
	"$home" | "$home"/*)
		rm -f "$link"
		echo "sandcast: removed the link $link -> $target" >&2
		;;
	*) echo "sandcast: kept $link, it no longer leads into $home" >&2 ;;
	esac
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

// PathHit is the first hit of a binary in one lookup order of the finished
// stage image.
type PathHit struct {
	Component string `json:"component"`
	Bin       string `json:"bin"`
	// Order is one of the order names below.
	Order string `json:"order"`
	Path  string `json:"path"`
	// Target is what Path leads to, "" when the image cannot resolve links.
	Target string `json:"target"`
}

// The lookup orders: the image PATH, the PATH the session script makes of
// the fallback session PATH, and the directories for administration tools,
// which count when a binary is on neither (nft and ip live there).
const (
	orderImage   = "image"
	orderSession = "session"
	orderSbin    = "sbin"
)

// pathHelper prints the first hit of a binary in a list of directories as
// one JSON line. A directory under the overmount home is left out, as the
// image PATH and the session PATH leave it out. A link into the home counts
// although nothing is there, because the workspace can supply it.
const pathHelper = `_first() {
  _oifs=$IFS; IFS=:; set -f
  for _d in $4; do
    case $_d in '' | [!/]* | "$_home" | "$_home"/*) continue ;; esac
    _f=$_d/$2
    if [ -f "$_f" ] && [ -x "$_f" ]; then _dl=; elif [ -L "$_f" ]; then _dl=1; else continue; fi
    IFS=$_oifs
    _to=$(_follow "$_f") || _to=
    IFS=:
    if [ -n "$_dl" ]; then case $_to in "$_home" | "$_home"/*) ;; *) continue ;; esac; fi
    printf '{"type":"path","component":"%s","bin":"%s","order":"%s","path":"%s","target":"%s"}\n' "$(_jsafe "$1")" "$(_jsafe "$2")" "$3" "$(_jsafe "$_f")" "$(_jsafe "$_to")"
    break
  done
  set +f; IFS=$_oifs
}
`

// pathScript is the part of the resolve script that finds the first hits of
// every binary of every component, "" for the container target.
func pathScript(p *plan.Plan) string {
	home := plan.OvermountPrefix(p)
	if home == "" {
		return ""
	}
	session := slices.Concat([]string{plan.MiseShimsDir}, plan.SessionPathDirsFor(p), plan.OpenShellDefaultPath)
	var b strings.Builder
	b.WriteString(shell.FollowLinks + pathHelper)
	fmt.Fprintf(&b, "_home=%s\n_session=%s\n", shell.Quote(home), shell.Quote(strings.Join(session, ":")))
	for _, c := range p.Components {
		for _, bin := range allBins(c) {
			key, name := shell.Quote(c.Key), shell.Quote(bin)
			fmt.Fprintf(&b, "_first %[1]s %[2]s %[3]s \"$PATH\"\n_first %[1]s %[2]s %[4]s \"$_session\"\n", key, name, orderImage, orderSession)
			if slices.Contains(c.PathBins, bin) {
				fmt.Fprintf(&b, "_first %s %s %s /usr/sbin:/sbin\n", key, name, orderSbin)
			}
		}
	}
	return b.String()
}

// allBins returns every name of a component, the primary binary first.
func allBins(c plan.Component) []string { return slices.Concat(c.Bins, c.Provides) }

// checkPaths judges the first hits after the installation. It fails when
// one of any component leads into the overmount home, or when the primary
// binary of a component whose copy was hidden or linked (PathBins) has no
// hit at all. For another binary of such a component without a hit it
// returns a notice.
func checkPaths(p *plan.Plan, hits []PathHit) ([]string, error) {
	home := plan.OvermountPrefix(p)
	if home == "" {
		return nil, nil
	}
	var notices []string
	var problems []error
	for _, c := range p.Components {
		for _, bin := range allBins(c) {
			found := false
			var inside *PathHit
			for i, h := range hits {
				if h.Component != c.Key || h.Bin != bin {
					continue
				}
				found = true
				if h.Order != orderSbin && h.Target != "" && plan.UnderOvermount(home, h.Target) && inside == nil {
					inside = &hits[i]
				}
			}
			switch {
			case inside != nil:
				problems = append(problems, fmt.Errorf("component %s: %s leads into the overmount home %s after the installation (%s -> %s), so the mounted workspace would provide it",
					c.Key, bin, home, inside.Path, inside.Target))
			case found || !slices.Contains(c.PathBins, bin):
			case bin == c.PathBins[0]:
				problems = append(problems, fmt.Errorf("component %s: %s is not on the PATH after the installation, and the workspace hides the copy of the base image", c.Key, bin))
			default:
				notices = append(notices, plan.Notice(plan.NoticeWorkspacePath, c.Key, bin+" is not on the PATH after the installation"))
			}
		}
	}
	return notices, errors.Join(problems...)
}
