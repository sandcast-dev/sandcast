package plan

import (
	"path"
	"strings"

	"github.com/rhuss/sandcast/internal/probe"
)

// cleanedPath is the result of cleanSearchPath.
type cleanedPath struct {
	// value is what is left, "" when neither a directory nor a special entry
	// is.
	value string
	// hidden is set when an entry under the overmount home was dropped,
	// relative when an empty or relative one was.
	hidden, relative bool
}

// cleanSearchPath drops the entries of a search path variable that would
// load code from the mounted workspace (spec 004 FR-021): those under the
// overmount home, and empty and relative ones, which resolve from the
// working directory. An entry is relative when it does not start with "/",
// which covers the templates of Lua such as ./?.lua. The special entry of
// the variable, which stands for the default path, stays in its place.
func cleanSearchPath(rule probe.SearchPath, value, overmount string) cleanedPath {
	sep := rule.Separators[:1]
	for _, s := range rule.Separators[1:] {
		value = strings.ReplaceAll(value, string(s), sep)
	}
	var c cleanedPath
	filter := func(list string) string {
		if list == "" {
			return ""
		}
		var kept []string
		for _, e := range strings.Split(list, sep) {
			switch {
			case rule.Special == probe.SpecialEllipsis && e == "...":
				kept = append(kept, e)
			case strings.HasPrefix(e, "/") && UnderOvermount(overmount, path.Clean(e)):
				c.hidden = true
			case !strings.HasPrefix(e, "/"):
				c.relative = true
			default:
				kept = append(kept, e)
			}
		}
		return strings.Join(kept, sep)
	}
	switch rule.Special {
	case probe.SpecialDouble:
		double := sep + sep
		parts := strings.Split(value, double)
		for i, p := range parts {
			parts[i] = filter(p)
		}
		c.value = strings.Join(parts, double)
	case probe.SpecialTrailing:
		list, trailing := strings.CutSuffix(value, sep)
		if c.value = filter(list); trailing {
			c.value += sep
		}
	default:
		c.value = filter(value)
	}
	return c
}

// cleanPathList drops the entries under the overmount home from any other
// variable that holds a colon list. Empty and relative entries stay, because
// an empty one can stand for a default (MANPATH).
func cleanPathList(value, overmount string) cleanedPath {
	var c cleanedPath
	var kept []string
	for _, e := range strings.Split(value, ":") {
		if e != "" && UnderOvermount(overmount, path.Clean(e)) {
			c.hidden = true
			continue
		}
		kept = append(kept, e)
	}
	if c.value = strings.Join(kept, ":"); strings.Trim(c.value, ":") == "" {
		c.value = ""
	}
	return c
}
