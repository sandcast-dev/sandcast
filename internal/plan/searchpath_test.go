package plan

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/probe"
)

// TestCleanSearchPath covers FR-021 for every variable of the table: which
// entries go, which stay in their place, and what a value without any
// directory left becomes.
func TestCleanSearchPath(t *testing.T) {
	type tc struct{ in, want string }
	colon := []tc{
		{"/sandbox/lib:/opt/a:/opt/b", "/opt/a:/opt/b"},
		{"src:/opt/a", "/opt/a"},
		{":/opt/a::/opt/b:", "/opt/a:/opt/b"},
		{"./x:../y", ""},
		{"/sandbox:/sandbox/../sandbox/x", ""},
		{"/opt/a", "/opt/a"},
	}
	ellipsis := slices.Concat(colon, []tc{{"...:/opt/a", "...:/opt/a"}, {"src:...:/sandbox/x", "..."}, {"/opt/a:...:rel:/opt/b", "/opt/a:...:/opt/b"}})
	lua := []tc{
		{"/sandbox/?.lua;/opt/?.lua", "/opt/?.lua"},
		{"./?.lua;;", ";;"},
		{";;", ";;"},
		{"/opt/?.lua;;", "/opt/?.lua;;"},
		{";;/opt/?.lua", ";;/opt/?.lua"},
		{"?.lua;/a/?.lua;;./?/init.lua;/b/?.lua", "/a/?.lua;;/b/?.lua"},
		{"/a/?.lua;", "/a/?.lua"},
		{"./?.lua", ""},
		{"/opt/a:/opt/b", "/opt/a:/opt/b"},
	}
	cases := map[string][]tc{
		"LD_LIBRARY_PATH": slices.Concat(colon, []tc{{"/opt/a;lib;/opt/b", "/opt/a:/opt/b"}}),
		"CLASSPATH":       slices.Concat(colon, []tc{{"/opt/jars/*:lib/*:/sandbox/jars/*", "/opt/jars/*"}}),
		"GEM_PATH": {
			{"/sandbox/gems:/opt/a", "/opt/a"}, {"/opt/a:", "/opt/a:"}, {"gems:/opt/a::", "/opt/a:"}, {"gems:", ":"}, {":", ":"}, {"gems", ""}, {":/opt/a", "/opt/a"},
		},
		"GUILE_LOAD_PATH":          ellipsis,
		"GUILE_LOAD_COMPILED_PATH": ellipsis,
	}
	for _, n := range []string{"NODE_PATH", "PYTHONPATH", "RUBYLIB", "PERL5LIB", "PERLLIB"} {
		cases[n] = colon
	}
	for _, p := range probe.SearchPaths {
		if p.Special == probe.SpecialDouble {
			cases[p.Name] = lua
		}
	}
	require.Len(t, cases, len(probe.SearchPaths), "every variable has cases")
	for name, list := range cases {
		rule, ok := probe.SearchPathOf(name)
		require.True(t, ok, name)
		for _, c := range list {
			got := cleanSearchPath(rule, c.in, "/sandbox")
			assert.Equal(t, c.want, got.value, "%s=%s", name, c.in)
			again := cleanSearchPath(rule, got.value, "/sandbox")
			assert.Equal(t, got.value, again.value, "%s=%s: cleaning twice changes nothing", name, c.in)
			assert.False(t, again.hidden, name)
		}
	}
}

// TestBuildCleansSearchPaths checks one variable of each kind through the
// whole plan, with its notice (acceptance scenario 5 of User Story 5).
func TestBuildCleansSearchPaths(t *testing.T) {
	in := testInputs(t, testManifest(), nil)
	in.Probe.Facts.Env = []probe.EnvVar{
		{Name: "CLASSPATH", Value: "lib:/opt/jars/*"},
		{Name: "GEM_PATH", Value: "vendor:"},
		{Name: "GUILE_LOAD_PATH", Value: "/sandbox/scm:..."},
		{Name: "LUA_PATH_5_4", Value: "./?.lua;;"},
		{Name: "LUA_CPATH", Value: "./?.so"},
		{Name: "PERLLIB", Value: "/opt/perl"},
	}
	p, err := Build(in)
	require.NoError(t, err)
	env := envMap(p.Image.Env)
	assert.Equal(t, "/opt/jars/*", env["CLASSPATH"])
	assert.Equal(t, ":", env["GEM_PATH"], "only the special entry is left, so the variable is not cleared")
	assert.Equal(t, "...", env["GUILE_LOAD_PATH"])
	assert.Equal(t, ";;", env["LUA_PATH_5_4"])
	assert.NotContains(t, env, "PERLLIB", "an unchanged variable is not written")
	assert.Equal(t, []string{"LUA_CPATH"}, p.Image.Cleared)
	for _, want := range []string{
		"workspace-path: image: base image variable CLASSPATH=lib:/opt/jars/* has entries that are not absolute, which resolve in the mounted workspace; the image environment and sessions keep /opt/jars/*",
		"workspace-path: image: base image variable LUA_PATH_5_4=./?.lua;; has entries that are not absolute, which resolve in the mounted workspace; the image environment and sessions keep ;;",
		"workspace-path: image: base image variable GUILE_LOAD_PATH=/sandbox/scm:... names entries under the overmount home /sandbox; the image environment and sessions keep ...",
		"workspace-path: image: base image variable LUA_CPATH=./?.so has only entries that are not absolute, which resolve in the mounted workspace, and is cleared in the image environment and unset in sessions; a tool that reads it would use the mounted workspace",
	} {
		assert.Contains(t, p.Notices, want)
	}
	script := SessionEnvScriptFor(p)
	assert.Contains(t, script, "export LUA_PATH_5_4=';;'\n")
	assert.Contains(t, script, "unset LUA_CPATH\n")
}
