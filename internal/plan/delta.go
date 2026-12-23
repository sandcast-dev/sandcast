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
	// ImagePath are the directories of the PATH the image ends up with, in
	// order. They decide the first hit a session finds.
	ImagePath []string
	// BasePath are the directories of the base image's PATH, from which the
	// session script completes the bare fallback PATH. Nil means ImagePath,
	// which differs only when a component or a harness sets PATH.
	BasePath []string
}

// DeltaFor derives the probe delta entry for one component from its probe
// check (data-model "Delta entry"). The returned reason is non-empty when
// the action is unresolvable. Decisions that depart from a plain present or
// missing result carry their notices in DeltaEntry.Notices (FR-002).
//
// The workspace rule (viewWorkspace) runs first. When every hit of one
// binary is hidden, the component counts as missing. So it does when a
// binary is linked, that is when the first hit a session finds is a link
// into the overmount home; the build then removes the link, and the
// component is installed or, when nothing can install it, unresolved. Only a
// locked mise component that the base image provides keeps its status and is
// shadowed, which the lockfile already decides. When the first hit of a
// binary lies in a directory under the home and another copy exists outside,
// a notice names it, and for the primary binary, which the check runs, the
// probed version may have come from the hidden hit and counts as unknown. A
// binary without any hit changes nothing. When a link cannot be removed, the
// component is missing and unresolvable, whatever could install it.
//
// Then, for a mise component with a lock entry, a present version equal to
// the locked one means skip, and a different or unknown one means shadow
// with the locked version (FR-001).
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
	locked := kind == component.KindMise && o.LockedVersion != ""

	basePath := o.BasePath
	if basePath == nil {
		basePath = o.ImagePath
	}
	v := viewWorkspace(check, c.ExtraBins(), o.ImagePath, basePath, o.OvermountHome)
	w := v.outcome(found, o.OvermountHome)
	e.Covered, e.Links = w.covered, w.links
	linked := len(v.linkedBins) > 0
	keeps := w.linked && locked && found && w.problem == ""
	switch {
	case w.covered && !keeps:
		// The plan reports the re-provisioning with its target (plan.Build,
		// RelocationNotice), so no notice here.
		e.Linked, e.IgnoredPaths = w.linked, w.ignored
		found = false
		e.InstalledVersion = ""
	case found:
		for _, l := range v.linkedBins {
			e.Notices = append(e.Notices, Notice(NoticeWorkspacePath, c.Key, fmt.Sprintf(
				"first PATH hit%s %s resolves under the overmount home %s; the build removes the link and installs locked %s",
				ofBin(l.name, l.primary), l.hit.String(o.OvermountHome), o.OvermountHome, o.LockedVersion)))
			primaryMixed = primaryMixed || l.primary
		}
		for _, m := range v.mixed {
			if slices.ContainsFunc(v.linkedBins, func(l linkedBin) bool { return l.name == m.name }) {
				continue
			}
			e.Notices = append(e.Notices, Notice(NoticeWorkspacePath, c.Key, fmt.Sprintf(
				"first PATH hit%s %s lies under the overmount home %s and is ignored; %s decides",
				ofBin(m.name, m.primary), m.hit.String(o.OvermountHome), o.OvermountHome, m.next)))
			// The check runs the primary binary, so only its hidden first hit
			// makes the probed version unknown.
			primaryMixed = primaryMixed || m.primary
		}
		e.IgnoredPaths = union(v.linked, v.inside)
		if primaryMixed {
			unknownVersion = true
			e.InstalledVersion = ""
		}
	}
	if w.problem != "" {
		e.Status, e.LinkProblem, e.Action = string(probe.StatusMissing), true, ActionUnresolvable
		return e, w.problem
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
	if locked {
		switch {
		case unknownVersion:
			e.Action = ActionShadow
			why := "base image version could not be read"
			if primaryMixed {
				why = "the probed version came from the ignored copy under the overmount home"
			}
			e.Notices = append(e.Notices, Notice(NoticeUnknownVersion, c.Key, fmt.Sprintf(
				"%s; installing locked %s", why, o.LockedVersion)))
		case sameVersion(check.Version, o.LockedVersion) && linked:
			// The base image copy is right, but one of its other binaries is
			// a link into the workspace; the shims come before it.
			e.Action = ActionShadow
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
