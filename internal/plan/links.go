package plan

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/rhuss/sandcast/internal/probe"
)

// The workspace rule judges every PATH hit of a component's binaries (spec
// 002 FR-003, spec 004 FR-018). A hit is hidden when its path or the file it
// resolves to lies under the overmount home. A hidden hit in a directory
// under the home is skipped at run time, because no image PATH and no
// session PATH names such a directory. A link from outside the home into it
// is not skipped: the mounted workspace supplies what it leads to, also when
// the image has nothing there, and also when the link in the home leads out
// of it again in the image.

// binHit is one PATH hit of a binary with the path it leads to ("" when the
// probe could not resolve it), or, when the way there passes through the
// overmount home, the first place in the home. dangling marks a link without an executable
// target.
type binHit struct {
	raw, real string
	dangling  bool
}

// hidden reports whether the hit lies under the overmount home, as the path
// PATH names or as the file it resolves to.
func (h binHit) hidden(overmount string) bool {
	return UnderOvermount(overmount, h.raw) || (h.real != "" && UnderOvermount(overmount, h.real))
}

// link reports whether the hit is found outside the overmount home and leads
// into it.
func (h binHit) link(overmount string) bool {
	return h.hidden(overmount) && !UnderOvermount(overmount, h.raw)
}

// String names the hit, with its target when only the target lies under
// the overmount home.
func (h binHit) String(overmount string) string {
	if h.real != h.raw && h.link(overmount) {
		return h.raw + " -> " + h.real
	}
	return h.raw
}

// binHits are the hits of one binary: hits on the image PATH, in its order,
// and more, the dangling links there and what the default session
// directories hold beyond the image PATH.
type binHits struct {
	name string
	hits []binHit
	more []binHit
}

// homeByName returns check with every target and step under resolved, the
// path the overmount home resolves to, named under the home itself, so that a
// link which leads there directly is judged like one that names the home. The
// paths of the hits stay, because the build removes links by them.
func homeByName(check probe.CheckResult, overmount, resolved string) probe.CheckResult {
	if overmount == "" || resolved == "" || resolved == overmount {
		return check
	}
	name := func(p string) string {
		if !UnderOvermount(resolved, path.Clean(p)) {
			return p
		}
		return overmount + strings.TrimPrefix(path.Clean(p), resolved)
	}
	names := func(list []string) []string {
		out := slices.Clone(list)
		for i, p := range out {
			out[i] = name(p)
		}
		return out
	}
	links := func(list []probe.Link) []probe.Link {
		out := slices.Clone(list)
		for i := range out {
			out[i].Target, out[i].Via = name(out[i].Target), names(out[i].Via)
		}
		return out
	}
	check.Bins = slices.Clone(check.Bins)
	for i, b := range check.Bins {
		b.Real, b.Via = names(b.Real), slices.Clone(b.Via)
		for j, v := range b.Via {
			b.Via[j] = names(v)
		}
		b.Dangling, b.Session = links(b.Dangling), links(b.Session)
		check.Bins[i] = b
	}
	return check
}

// binHitsOf returns the hits of every name of the check, the primary binary
// first.
func binHitsOf(check probe.CheckResult, overmount string) []binHits {
	leadsTo := func(target string, via []string) string {
		if !UnderOvermount(overmount, target) {
			for _, v := range via {
				if v = path.Clean(v); UnderOvermount(overmount, v) {
					return v
				}
			}
		}
		return target
	}
	out := make([]binHits, 0, len(check.Bins))
	for _, b := range check.Bins {
		bh := binHits{name: b.Name}
		for i, p := range b.Paths {
			h := binHit{raw: p}
			if i < len(b.Real) {
				h.real = b.Real[i]
			}
			if i < len(b.Via) {
				h.real = leadsTo(h.real, b.Via[i])
			}
			bh.hits = append(bh.hits, h)
		}
		for _, l := range b.Dangling {
			bh.more = append(bh.more, binHit{raw: l.Path, real: leadsTo(l.Target, l.Via), dangling: true})
		}
		for _, l := range b.Session {
			bh.more = append(bh.more, binHit{raw: l.Path, real: leadsTo(l.Target, l.Via), dangling: l.Dangling})
		}
		out = append(out, bh)
	}
	return out
}

// lookupOrders returns the two orders a session searches: the image PATH
// without the entries the image leaves out (splitOvermountPath), and the
// PATH the session script makes of the fallback session PATH
// (sessionLookupPath), which starts from the base image's PATH.
func lookupOrders(imagePath, basePath []string, overmount string) [][]string {
	image, _ := splitOvermountPath(imagePath, overmount)
	return [][]string{image, sessionLookupPath(basePath, overmount)}
}

// linked returns the first hit of the binary in one of the orders when it
// is a link into the overmount home. The first hit is the first one outside
// the home; a dangling link counts only when it leads into the home.
func (b binHits) linked(orders [][]string, overmount string) (binHit, bool) {
	byDir := map[string]binHit{}
	var dirs []string
	for _, h := range slices.Concat(b.hits, b.more) {
		d := path.Dir(path.Clean(h.raw))
		if _, dup := byDir[d]; dup || UnderOvermount(overmount, d) || h.dangling && !h.link(overmount) {
			continue
		}
		byDir[d] = h
		dirs = append(dirs, d)
	}
	for i, order := range orders {
		if i == 0 && len(order) == 0 {
			// A probe result without the PATH fact: the hits are in its order.
			order = dirs
		}
		for _, d := range order {
			if h, ok := byDir[path.Clean(d)]; ok {
				if h.link(overmount) {
					return h, true
				}
				break
			}
		}
	}
	return binHit{}, false
}

// workspaceView is what the workspace rule finds for one component.
type workspaceView struct {
	// hidden names the hits of the binaries whose every hit is hidden.
	hidden []string
	// linked names the hidden hits of the binaries that are linked, and
	// linkedBins the first hit of each.
	linked     []string
	linkedBins []linkedBin
	// mixed are the binaries whose first hit lies in a directory under the
	// home while another copy exists outside, and inside their hidden hits.
	mixed  []mixedBin
	inside []string
	// links are the paths of every link of the component's binaries into the
	// home.
	links []string
}

type linkedBin struct {
	name    string
	primary bool
	hit     binHit
}

type mixedBin struct {
	name    string
	primary bool
	hit     binHit
	next    string
}

// workspaceOutcome is what the workspace rule decides for one component.
type workspaceOutcome struct {
	// covered is set when a binary is hidden or linked. The build then
	// removes links and checks the binaries after the installation.
	covered bool
	links   []string
	// linked is set when only a link, and no hidden binary, is the reason;
	// ignored names the hits.
	linked  bool
	ignored []string
	// problem is why a link cannot be removed, so that nothing can provide
	// the component.
	problem string
}

// outcome decides for a component of which the image has a copy (found) or
// not. Without one, hidden binaries change nothing, as it is installed anyway.
func (v workspaceView) outcome(found bool, overmount string) workspaceOutcome {
	hidden := found && len(v.hidden) > 0
	if !hidden && len(v.linkedBins) == 0 {
		return workspaceOutcome{}
	}
	o := workspaceOutcome{covered: true, links: v.links, linked: !hidden, ignored: v.hidden, problem: unsafeLink(v.links, overmount)}
	if o.linked {
		o.ignored = union(v.linked)
	}
	return o
}

// viewWorkspace judges the hits of a component. extra are its names that
// come from provides only; they are judged for links, never for hits that
// lie under the home at every place. imagePath is the PATH the image ends up
// with, basePath the one of the base image.
func viewWorkspace(check probe.CheckResult, extra, imagePath, basePath []string, overmount string) workspaceView {
	var v workspaceView
	if overmount == "" {
		return v
	}
	orders := lookupOrders(imagePath, basePath, overmount)
	for i, b := range binHitsOf(check, overmount) {
		var in []string
		next := ""
		for _, h := range b.hits {
			switch {
			case h.hidden(overmount):
				in = append(in, h.String(overmount))
			case next == "":
				next = h.raw
			}
		}
		for _, h := range slices.Concat(b.hits, b.more) {
			if h.link(overmount) && !slices.Contains(v.links, h.raw) {
				v.links = append(v.links, h.raw)
			}
		}
		if h, ok := b.linked(orders, overmount); ok {
			for _, m := range b.more {
				if m.link(overmount) {
					in = append(in, m.String(overmount))
				}
			}
			v.linked = append(v.linked, in...)
			v.linkedBins = append(v.linkedBins, linkedBin{name: b.name, primary: i == 0, hit: h})
		}
		if slices.Contains(extra, b.name) || len(b.hits) == 0 {
			continue
		}
		switch {
		case next == "":
			v.hidden = append(v.hidden, in...)
		case UnderOvermount(overmount, b.hits[0].raw):
			v.mixed = append(v.mixed, mixedBin{name: b.name, primary: i == 0, hit: b.hits[0], next: next})
			v.inside = append(v.inside, in...)
		}
	}
	slices.Sort(v.links)
	return v
}

// unsafeLink returns the reason why a link cannot be removed from the image:
// its path holds characters beyond those of a plain path. "" means that all
// can be removed.
func unsafeLink(links []string, overmount string) string {
	for _, l := range links {
		if !PlainPath(l) {
			return fmt.Sprintf("the link %s leads into the overmount home %s and cannot be removed safely, because its path holds characters that need quoting", l, overmount)
		}
	}
	return ""
}

// ofBin names a binary other than the primary one in a notice.
func ofBin(name string, primary bool) string {
	if primary {
		return ""
	}
	return " of " + name
}

// union returns the distinct values of the lists in their order.
func union(lists ...[]string) []string {
	var out []string
	for _, s := range slices.Concat(lists...) {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}
