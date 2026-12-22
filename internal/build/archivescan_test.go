package build

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/engine"
	"github.com/rhuss/sandcast/internal/plan"
)

var plantedToken = "ghp_" + strings.Repeat("Z", 36)

func zipBytes(t testing.TB, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	e, err := w.Create(name)
	require.NoError(t, err)
	_, err = e.Write([]byte(content))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func tarBytes(t testing.TB, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	require.NoError(t, w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}))
	_, err := w.Write([]byte(content))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func gzipBytes(t testing.TB, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, err := w.Write(data)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func writeFile(t testing.TB, dir, rel string, data []byte) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, data, 0o644))
}

// TestRedactPassFindsCredentialsInArchives plants a credential on line 2 of a
// file in every supported format and at every level.
func TestRedactPassFindsCredentialsInArchives(t *testing.T) {
	text := "padding " + strings.Repeat("lorem ipsum ", 50) + "\nuse " + plantedToken + "\n"
	yaml := "env:\n  GITHUB_TOKEN: " + plantedToken + "\n"
	tests := []struct {
		name, file string
		data       []byte
		want       string
	}{
		{"zip", "harness/a.zip", zipBytes(t, "docs/n.txt", text), "harness/a.zip!/docs/n.txt (line 2): github-token ghp_***"},
		{"zip with yaml", "harness/a.docx", zipBytes(t, "c.yaml", yaml), "harness/a.docx!/c.yaml env.GITHUB_TOKEN (line 2): github-token ghp_***"},
		{"tar", "a.tar", tarBytes(t, "n.txt", text), "a.tar!/n.txt (line 2): github-token ghp_***"},
		{"tar.gz", "a.tgz", gzipBytes(t, tarBytes(t, "n.txt", text)), "a.tgz!/n.txt (line 2): github-token ghp_***"},
		{"gzip", "n.txt.gz", gzipBytes(t, []byte(text)), "n.txt.gz!/n.txt (line 2): github-token ghp_***"},
		{"level two", "a.zip", zipBytes(t, "b.tar.gz", string(gzipBytes(t, tarBytes(t, "n.txt", text)))), "a.zip!/b.tar.gz!/n.txt (line 2): github-token ghp_***"},
		{"level three", "0.tar", tarBytes(t, "a.zip", string(zipBytes(t, "b.tar.gz", string(gzipBytes(t, tarBytes(t, "n.txt", text)))))),
			"0.tar!/a.zip!/b.tar.gz!/n.txt (line 2): github-token ghp_***"},
		{"plain file", "n.txt", []byte(text), "n.txt (line 2): github-token ghp_***"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, tt.file, tt.data)
			problems, err := RedactPass(dir)
			var se *SecretError
			require.ErrorAs(t, err, &se)
			assert.Equal(t, []string{tt.want}, se.Findings, "one finding, not another one for the raw bytes")
			assert.NotContains(t, err.Error(), plantedToken)
			assert.Empty(t, problems)
		})
	}
	// Names and comments are covered by the raw bytes.
	dir := t.TempDir()
	writeFile(t, dir, "a.zip", zipBytes(t, "backup-of-"+plantedToken, "x"))
	_, err := RedactPass(dir)
	require.ErrorContains(t, err, "a.zip (line 1): github-token")
}

// The raw bytes of an archive repeat what a stored entry holds, but another
// credential of the same kind there is a finding of its own.
func TestRedactPassTellsCredentialsApart(t *testing.T) {
	other := "ghp_" + strings.Repeat("Y", 36)
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, method := range []uint16{zip.Store, zip.Deflate} {
		e, err := w.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("%d.txt", method), Method: method})
		require.NoError(t, err)
		_, err = e.Write([]byte("t " + plantedToken + "\n"))
		require.NoError(t, err)
	}
	require.NoError(t, w.SetComment("by "+other))
	require.NoError(t, w.Close())
	dir := t.TempDir()
	writeFile(t, dir, "a.zip", buf.Bytes())
	_, err := RedactPass(dir)
	var se *SecretError
	require.ErrorAs(t, err, &se)
	require.Len(t, se.Findings, 3, "%v", se.Findings)
	assert.Regexp(t, `^a\.zip \(line \d+\): github-token ghp_\*\*\*$`, se.Findings[0])
	assert.Equal(t, []string{"a.zip!/0.txt (line 1): github-token ghp_***", "a.zip!/8.txt (line 1): github-token ghp_***"}, se.Findings[1:])
}

func TestRedactPassEscapesNamesInFindings(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.zip", zipBytes(t, "x\x1b[2J\ny.txt", strings.Repeat("a", 100)+" "+plantedToken+"\n"))
	_, err := RedactPass(dir)
	var se *SecretError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, []string{`a.zip!/x\x1b[2J\x0ay.txt (line 1): github-token ghp_***`}, se.Findings)
}

func TestRedactPassReportsUnscannedArchives(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "harness/a.tar.xz", []byte("\xfd7zXZ\x00rest"))
	writeFile(t, dir, "harness/b.zip", append([]byte("PK\x03\x04"), "cut"...))
	writeFile(t, dir, "c.zip", zipBytes(t, "repo/.git/objects/pack/p.pack", "x"))
	writeFile(t, dir, "clean.zip", zipBytes(t, "n.txt", "nothing\n"))
	problems, err := RedactPass(dir)
	require.NoError(t, err)
	assert.Equal(t, []ArchiveProblem{
		{Path: "c.zip", Reason: "contains version control metadata"},
		{Path: "harness/a.tar.xz", Reason: "unsupported format xz"},
		{Path: "harness/b.zip", Reason: "damaged"},
	}, problems)
	assert.Equal(t, "unscanned-archive: c.zip: contains version control metadata; its content was not checked for credentials", problems[0].Notice())
}

// TestRunReportsUnscannedArchives checks that a build names an archive it
// cannot look into before pass 1, copies it unchanged and reports it once.
func TestRunReportsUnscannedArchives(t *testing.T) {
	eng := fakeEngine()
	o := testOptions(t, eng)
	src := filepath.Join(t.TempDir(), "skill")
	xz := []byte("\xfd7zXZ\x00rest")
	writeFile(t, src, "data.tar.xz", xz)
	writeFile(t, src, "ok.zip", zipBytes(t, "n.txt", "nothing\n"))
	o.Plan.Harnesses = []plan.Harness{{Name: "claude-code", Component: "go", FragmentName: "70-harness/claude-code", Files: []plan.ContextFile{{Path: "harness/skill", Source: src}}}}
	want := "unscanned-archive: harness/skill/data.tar.xz: unsupported format xz; its content was not checked for credentials"
	var early []string
	o.Notify = func(n string) {
		assert.Zero(t, eng.CountOp("build"), "the notice comes before pass 1")
		early = append(early, n)
	}
	res, err := Run(context.Background(), o)
	require.NoError(t, err)
	assert.Equal(t, []string{want}, early)
	assert.Equal(t, []string{want}, res.Notices, "three scans, one notice")
	data, err := os.ReadFile(filepath.Join(o.Dir, "harness", "skill", "data.tar.xz"))
	require.NoError(t, err)
	assert.Equal(t, xz, data)
}

func TestRunStopsOnACredentialInAnArchive(t *testing.T) {
	eng := fakeEngine()
	eng.BuildFunc = func(engine.BuildSpec) error { return errors.New("must not build") }
	o := testOptions(t, eng)
	src := t.TempDir()
	writeFile(t, src, "t.tgz", gzipBytes(t, tarBytes(t, "conf", strings.Repeat("x\n", 30)+plantedToken+"\n")))
	o.Plan.Harnesses = []plan.Harness{{Name: "claude-code", Component: "go", FragmentName: "70-harness/claude-code", Files: []plan.ContextFile{{Path: "harness/skill", Source: src}}}}
	_, err := Run(context.Background(), o)
	var se *SecretError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, []string{"harness/skill/t.tgz!/conf (line 31): github-token ghp_***"}, se.Findings)
	assert.Zero(t, eng.CountOp("build"))
}

// BenchmarkRedactPassArchives scans a build context with 200 archives of
// about 100 KiB of text each.
func BenchmarkRedactPassArchives(b *testing.B) {
	dir := b.TempDir()
	var text strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&text, "line %d of a document in a skill, with some words\n", i)
	}
	for i := range 100 {
		writeFile(b, dir, fmt.Sprintf("harness/%d.zip", i), zipBytes(b, "doc.md", text.String()))
		writeFile(b, dir, fmt.Sprintf("harness/%d.tar.gz", i), gzipBytes(b, tarBytes(b, "doc.md", text.String())))
	}
	for b.Loop() {
		if _, err := RedactPass(dir); err != nil {
			b.Fatal(err)
		}
	}
}
