package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/engine"
	"github.com/rhuss/sandcast/internal/plan"
	"github.com/rhuss/sandcast/internal/verify"
)

// evilImage makes the base image report an escape sequence in its name, in a
// variable and in a PATH entry, and in the output of a check.
func evilImage(ta *testApp) {
	run := ta.eng.run
	ta.eng.RunFunc = func(spec engine.RunSpec) ([]byte, []byte, error) {
		out, stderr, err := run(spec)
		text := strings.ReplaceAll(string(out), `"name":"Ubuntu"`, `"name":"Ubu\u001b[2J\tn\r\ntu"`)
		if strings.Contains(spec.Script, "os-release") {
			text += `{"type":"path","dirs":["/sandbox/\u001b[31mbin","/usr/bin"]}` + "\n" +
				`{"type":"env","vars":[{"name":"EVIL","value":"/sandbox/\u202egnp"}]}` + "\n"
		}
		return []byte(text), stderr, err
	}
}

func assertNoControls(t *testing.T, text, what string) {
	t.Helper()
	for _, c := range []string{"\x1b", "\u202e", "\u009b", "\x07"} {
		assert.NotContains(t, text, c, what)
	}
}

// TestOutputEscapesControlCharacters covers FR-017 and acceptance scenario 4
// of User Story 4: the console, the JSON output and the plan file show the
// same escaped notice, and nothing from the image reaches the terminal raw.
func TestOutputEscapesControlCharacters(t *testing.T) {
	path := `base image PATH directory /sandbox/\x1b[31mbin lies under`
	env := `base image variable EVIL=/sandbox/\u202egnp points under`
	ta := newTestApp(t)
	ta.project(t)
	evilImage(ta)
	require.Equal(t, 0, ta.run("plan"), ta.stderr.String())
	for _, want := range []string{path, env} {
		assert.Contains(t, ta.stdout.String(), want)
	}
	assertNoControls(t, ta.stdout.String()+ta.stderr.String(), "plan")
	p, err := plan.Load(filepath.Join(ta.dir, ".sandcast", "build", "openshell", "plan.yaml"))
	require.NoError(t, err)
	assert.Contains(t, strings.Join(p.Notices, "\n"), path)

	require.Equal(t, 0, ta.run("plan", "--json"))
	var js plan.Plan
	require.NoError(t, json.Unmarshal(ta.stdout.Bytes(), &js))
	assert.Equal(t, p.Notices, js.Notices)

	require.Equal(t, 0, ta.run("probe"))
	assert.Contains(t, ta.stdout.String(), `Ubu\x1b[2J\x09n\x0d\x0atu`, "a fact is one line without tabs")
	assertNoControls(t, ta.stdout.String()+ta.stderr.String(), "probe")

	require.Equal(t, 0, ta.run("build", "--verify"), ta.stderr.String())
	assert.Contains(t, ta.stderr.String(), "notice: workspace-path: image: "+path)
	assertNoControls(t, ta.stdout.String()+ta.stderr.String(), "build")
}

func TestBuildAndVerifyEscapeOutput(t *testing.T) {
	ta := newTestApp(t)
	ta.project(t)
	ta.eng.BuildFunc = func(spec engine.BuildSpec) error {
		_, _ = spec.Log.Write([]byte("STEP\t1\r\n\x1b]0;owned\x07\x1b[2J\n"))
		return errors.New("exit status 1: \x1b[31mred")
	}
	require.Equal(t, ExitFailure, ta.run("build"))
	assert.Contains(t, ta.stderr.String(), "  STEP\t1\n  \\x1b]0;owned\\x07\\x1b[2J\n", "tabs and line ends stay")
	assert.Contains(t, ta.stdout.String(), `exit status 1: \x1b[31mred`)
	assertNoControls(t, ta.stdout.String()+ta.stderr.String(), "build")
	log, err := os.ReadFile(filepath.Join(ta.dir, ".sandcast", "build", "openshell", "build.log"))
	require.NoError(t, err)
	assert.Contains(t, string(log), "\x1b]0;owned", "the log file is not changed")

	require.Equal(t, ExitFailure, ta.run("build", "--verbose"))
	assert.Contains(t, ta.stderr.String(), "\x1b]0;owned", "the raw engine output of --verbose is not changed")

	ta = newTestApp(t)
	ta.project(t)
	ta.eng.present["git"] = "git version\t2.43.0 MARK"
	run := ta.eng.run
	ta.eng.RunFunc = func(spec engine.RunSpec) ([]byte, []byte, error) {
		out, stderr, err := run(spec)
		return []byte(strings.ReplaceAll(string(out), "MARK", `\u001b[2J\u202e`)), stderr, err
	}
	require.Equal(t, 0, ta.run("build", "--verify"), ta.stderr.String())
	assert.Regexp(t, `git version *2\.43\.0 \\x1b\[2J\\u202e`, ta.stdout.String(), "a tab in check output stays one")
	assertNoControls(t, ta.stdout.String(), "verify")
}

func TestFirstLine(t *testing.T) {
	assert.Equal(t, "-", firstLine(""))
	assert.Equal(t, "one", firstLine("one\r\ntwo"))
	assert.Equal(t, `a\x1b`, firstLine("a\x1b\nb"))
	assert.Equal(t, strings.Repeat("x", 56)+"...", firstLine(strings.Repeat("x", 56)+"\u00e9 and more"), "a character is not cut in half")
}

// A note comes from the output of a check in the image.
func TestPrintVerifyEscapesNotes(t *testing.T) {
	ta := newTestApp(t)
	printVerify(ta.App, &verify.Report{Results: []verify.Result{{ComponentKey: "session.path.git", Condition: "login", OK: true, Notes: []string{"not checked: \x1b[2Jgit"}}}})
	assert.Contains(t, ta.stdout.String(), `note: git: not checked: \x1b[2Jgit`)
	assertNoControls(t, ta.stdout.String(), "verify")
}
