// Package binname holds the one rule for a valid binary name. Component
// definitions, manifest entries and probe requests all use it, so a manifest
// entry promoted to a recipe keeps its binaries valid.
package binname

import "regexp"

// pattern is the binary name pattern of contracts/manifest-component.md.
var pattern = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)

// Valid reports whether name is a bare command name: no path, no white space
// and no shell syntax. The probe passes the binaries of a component as one
// space-separated list, and verify runs command -v on each.
func Valid(name string) bool {
	return pattern.MatchString(name) && name != "." && name != ".."
}
