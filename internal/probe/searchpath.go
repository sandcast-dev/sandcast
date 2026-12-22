package probe

// SearchPath is one environment variable that lists where a dynamic loader
// or a language runtime looks for code. An empty or relative entry can load
// code from the working directory, the mounted workspace in a session, so
// the env fact records these variables whatever their value and the plan
// drops such entries (#18, #24). The rules were checked against the source
// or the documented behavior of each program.
type SearchPath struct {
	Name string
	// Separators split the value; the first one joins it again.
	Separators string
	// Special is the entry with a meaning of its own, which stays.
	Special Special
}

// Special is an entry of a search path that is no directory.
type Special int

const (
	// SpecialNone means that every entry is a directory or a template. An
	// empty one means the current directory (LD_LIBRARY_PATH, CLASSPATH) or
	// nothing (Perl skips it).
	SpecialNone Special = iota
	// SpecialEllipsis is the entry "...", which Guile replaces by its
	// default path. Without it Guile appends the default path.
	SpecialEllipsis
	// SpecialTrailing is a separator at the end of the value, for which
	// RubyGems adds its default path.
	SpecialTrailing
	// SpecialDouble is a doubled separator, which Lua replaces by its
	// default path. Without it Lua does not search the default path.
	SpecialDouble
)

// SearchPaths is the table of the search path variables sandcast cleans.
var SearchPaths = append([]SearchPath{
	{Name: "LD_LIBRARY_PATH", Separators: ":;"},
	{Name: "NODE_PATH", Separators: ":"},
	{Name: "PYTHONPATH", Separators: ":"},
	{Name: "RUBYLIB", Separators: ":"},
	{Name: "PERL5LIB", Separators: ":"},
	{Name: "PERLLIB", Separators: ":"},
	// An entry such as /opt/lib/* names every jar file in a directory.
	{Name: "CLASSPATH", Separators: ":"},
	{Name: "GEM_PATH", Separators: ":", Special: SpecialTrailing},
	{Name: "GUILE_LOAD_PATH", Separators: ":", Special: SpecialEllipsis},
	{Name: "GUILE_LOAD_COMPILED_PATH", Separators: ":", Special: SpecialEllipsis},
}, luaPaths()...)

// luaPaths returns LUA_PATH, LUA_CPATH and their versioned forms, which win
// over the plain ones in the Lua of that version.
func luaPaths() []SearchPath {
	var out []SearchPath
	for _, name := range []string{"LUA_PATH", "LUA_CPATH"} {
		for _, version := range []string{"", "_5_1", "_5_2", "_5_3", "_5_4", "_5_5"} {
			out = append(out, SearchPath{Name: name + version, Separators: ";", Special: SpecialDouble})
		}
	}
	return out
}

// SearchPathOf returns the rule for the variable name.
func SearchPathOf(name string) (SearchPath, bool) {
	for _, p := range SearchPaths {
		if p.Name == name {
			return p, true
		}
	}
	return SearchPath{}, false
}

func searchPathNames() []string {
	names := make([]string, 0, len(SearchPaths))
	for _, p := range SearchPaths {
		names = append(names, p.Name)
	}
	return names
}
