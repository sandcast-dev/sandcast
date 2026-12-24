package plan

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/rhuss/sandcast/internal/component"
	"github.com/rhuss/sandcast/internal/probe"
)

// PackageManagerNone is the probe value for images without a supported
// package manager.
const PackageManagerNone = "none"

// DeltaOptions are the plan inputs DeltaFor uses besides the component and
// its probe check.
type DeltaOptions struct {
	// PackageManager is the probed package manager.
	PackageManager string
	// LockedVersion is the version mise.lock locks for the component on the
	// target platform. Empty means no lock entry (or not a mise component),
	// and today's rules apply.
	LockedVersion string
	// Platform is the target platform (linux/arm64), named in notices.
	Platform string
	// OvermountHome is the base image's overmount home for the OpenShell
	// target (plan.OvermountPrefix: the registry entry's overmount_home,
	// recorded as base_image.overmount_home, /sandbox by default), the path
	// the workspace volume is mounted over. Empty (the container target)
	// turns the workspace rule off.
	OvermountHome string
}

// DeltaFor derives the probe delta entry for one component from its probe
// check (data-model "Delta entry"). The returned reason is non-empty when
// the action is unresolvable. Decisions that depart from a plain present or
// missing result carry their notices in DeltaEntry.Notices (FR-002).
//
// The workspace rule (FR-003) runs first, for every binary of the component.
// A PATH hit is hidden when its path or the file it resolves to lies under
// the overmount home. A hidden hit in a directory under the home is skipped
// at run time, because such directories leave the image PATH and the session
// PATH; a hidden hit that is a link from outside the home into it is not.
// When every hit of one binary is hidden, the component counts as missing;
// when only the first PATH hit of a binary is, a notice names it, and for the
// primary binary, which the check runs,
// the probed version may have come from the hidden hit and counts as
// unknown. A binary without any hit changes nothing. Then, for a mise
// component with a lock entry, a present version equal to the locked one
// means skip, and a different or unknown one means shadow with the locked
// version (FR-001). A secondary binary whose first PATH hit is a symlink from
// outside the home into it stays first on the session PATH, so a locked
// mise component is shadowed then even with an equal version, and its shims
// come first; without a lock entry it is not (a known limitation).
func DeltaFor(c *component.Component, selector string, check probe.CheckResult, o DeltaOptions) (DeltaEntry, string) {
	e := DeltaEntry{
		ComponentKey:     c.Key,
		Status:           string(check.Status),
		InstalledVersion: check.Version,
		RequiredVersion:  selector,
		LockedVersion:    o.LockedVersion,
	}
	if selector == "latest" {
		e.RequiredVersion = ""
	}
	kind := c.Kind()
	found := check.Status == probe.StatusPresent || check.Status == probe.StatusIncompatible
	unknownVersion := check.Version == ""
	primaryMixed := false
	// linkFirst is set when a secondary binary's first PATH hit is a
	// symlink outside the overmount home into it: the session PATH keeps
	// that directory, so the symlink still wins the lookup and only the
	// mise shims, put first by a shadow, come before it.
	linkFirst := false
	if found && o.OvermountHome != "" {
		// inside collects the hidden hits; hiddenBins the hits of the
		// binaries that have no other; mixedNotices one
		// notice per binary whose first PATH hit is hidden but has a copy
		// outside.
		var inside, hiddenBins, mixedNotices []string
		for i, b := range binHitsOf(check) {
			var in, out []string
			for _, h := range b.hits {
				if h.hidden(o.OvermountHome) {
					in = append(in, h.String(o.OvermountHome))
				} else {
					out = append(out, h.raw)
				}
			}
			inside = append(inside, in...)
			switch {
			case len(b.hits) == 0:
			case len(out) == 0:
				// Every hit of this binary is hidden: the tool counts as
				// missing.
				hiddenBins = append(hiddenBins, in...)
			case b.hits[0].hidden(o.OvermountHome):
				first := "first PATH hit"
				if i > 0 {
					first = "first PATH hit of " + b.name
				}
				link := !UnderOvermount(o.OvermountHome, b.hits[0].raw)
				msg := fmt.Sprintf("%s %s lies under the overmount home %s and is ignored; %s decides",
					first, b.hits[0].String(o.OvermountHome), o.OvermountHome, out[0])
				if link {
					msg = fmt.Sprintf("%s %s resolves under the overmount home %s and still comes first on PATH, so the mounted workspace provides it; %s is the next copy",
						first, b.hits[0].String(o.OvermountHome), o.OvermountHome, out[0])
				}
				mixedNotices = append(mixedNotices, Notice(NoticeWorkspacePath, c.Key, msg))
				// The check runs the primary binary, so only its hidden
				// first hit makes the probed version unknown.
				primaryMixed = primaryMixed || i == 0
				linkFirst = linkFirst || (i > 0 && link)
			}
		}
		switch {
		case len(hiddenBins) > 0:
			// The plan reports the re-provisioning with its target
			// (plan.Build, RelocationNotice), so no notice here.
			e.IgnoredPaths = hiddenBins
			found = false
			primaryMixed = false
			e.InstalledVersion = ""
		case len(mixedNotices) > 0:
			e.Notices = append(e.Notices, mixedNotices...)
			e.IgnoredPaths = inside
			if primaryMixed {
				unknownVersion = true
				e.InstalledVersion = ""
			}
		}
	}
	if !found {
		e.Status = string(probe.StatusMissing)
		if kind == component.KindPackage {
			if reason := packageProblem(c, o.PackageManager); reason != "" {
				e.Action = ActionUnresolvable
				return e, reason
			}
		}
		e.Action = ActionInstall
		return e, ""
	}
	if kind == component.KindMise && o.LockedVersion != "" {
		switch {
		case unknownVersion:
			e.Action = ActionShadow
			why := "base image version could not be read"
			if primaryMixed {
				why = "the probed version came from the ignored copy under the overmount home"
			}
			e.Notices = append(e.Notices, Notice(NoticeUnknownVersion, c.Key, fmt.Sprintf(
				"%s; installing locked %s", why, o.LockedVersion)))
		case linkFirst && sameVersion(check.Version, o.LockedVersion):
			e.Action = ActionShadow
			e.Notices = append(e.Notices, Notice(NoticeWorkspacePath, c.Key, fmt.Sprintf(
				"installing locked %s so that the mise shims come before the symlink into the overmount home", o.LockedVersion)))
		case sameVersion(check.Version, o.LockedVersion):
			e.Action = ActionSkip
		default:
			e.Action = ActionShadow
			e.Notices = append(e.Notices, Notice(NoticeLockfileShadow, c.Key, fmt.Sprintf(
				"base image has %s, mise.lock pins %s for %s; installing %s",
				check.Version, o.LockedVersion, orUnknown(o.Platform), o.LockedVersion)))
		}
		return e, ""
	}
	// Without a lock entry, a copy outside the overmount home counts as
	// present whatever version the hidden hit reported.
	if check.Status == probe.StatusPresent || primaryMixed {
		e.Action = ActionSkip
		return e, ""
	}
	if kind == component.KindMise {
		e.Action = ActionShadow
		return e, ""
	}
	e.Action = ActionUnresolvable
	return e, fmt.Sprintf("the base image has %s %s, which does not satisfy %q; a %s installer cannot install a second version",
		c.Key, orUnknown(check.Version), selector, kind)
}

// binHit is one PATH hit of a binary with its resolved target ("" when the
// probe could not resolve it).
type binHit struct{ raw, real string }

// hidden reports whether the hit lies under the overmount home, as the path
// PATH names or as the file it resolves to.
func (h binHit) hidden(overmount string) bool {
	return UnderOvermount(overmount, h.raw) || (h.real != "" && UnderOvermount(overmount, h.real))
}

// String names the hit, with its target when only the target lies under
// the overmount home.
func (h binHit) String(overmount string) string {
	if h.real != "" && h.real != h.raw && !UnderOvermount(overmount, h.raw) && UnderOvermount(overmount, h.real) {
		return h.raw + " -> " + h.real
	}
	return h.raw
}

type binHits struct {
	name string
	hits []binHit
}

// binHitsOf returns the PATH hits of every binary of the check, the first
// one primary.
func binHitsOf(check probe.CheckResult) []binHits {
	out := make([]binHits, 0, len(check.Bins))
	for _, b := range check.Bins {
		bh := binHits{name: b.Name}
		for i, p := range b.Paths {
			h := binHit{raw: p}
			if i < len(b.Real) {
				h.real = b.Real[i]
			}
			bh.hits = append(bh.hits, h)
		}
		out = append(out, bh)
	}
	return out
}

// sameVersion compares a probed and a locked version, ignoring a leading v.
func sameVersion(present, locked string) bool {
	return strings.TrimPrefix(present, "v") == strings.TrimPrefix(locked, "v")
}

// packageProblem explains why a package component cannot be installed with
// the probed package manager, or returns "".
func packageProblem(c *component.Component, packageManager string) string {
	if packageManager == "" || packageManager == PackageManagerNone {
		return "the base image has no supported package manager (apt-get, dnf, yum, apk)"
	}
	if len(c.Installer.Package.Packages[packageManager]) == 0 {
		known := slices.Sorted(maps.Keys(c.Installer.Package.Packages))
		return fmt.Sprintf("no %s packages defined for %s (defined for: %v)", packageManager, c.Key, known)
	}
	return ""
}

func orUnknown(v string) string {
	if v == "" {
		return "(unknown version)"
	}
	return v
}
