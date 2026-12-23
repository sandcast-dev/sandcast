package build

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/engine"
	"github.com/rhuss/sandcast/internal/plan"
	"github.com/rhuss/sandcast/internal/testutil"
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

// decoded returns the bytes of a bzip2 file, which Go cannot write.
func decoded(t testing.TB, s string) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(s)
	require.NoError(t, err)
	return data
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
		{"bzip2", "n.txt.bz2", decoded(t, "QlpoOTFBWSZTWeSVmpgAAAdTgAAQQAAAEILBygAgACIaANBA0DQEOAsbhrDp5vF3JFOFCQ5JWamA"), "n.txt.bz2!/n.txt (line 2): github-token ghp_***"},
		{"tar.bz2", "a.tbz2", decoded(t, "QlpoOTFBWSZTWS7KU5kAAHJbgMqQQAFlgAAY4sHeQEgIIABUMqepkADEAeKCUUeU0GgANGhKv5VBAgwgIUyjAja9SAgoXbZNRyz2Kg6hE0ISUJpKMa8DSHlVMvc+2+dVYPeyvpqSQPxdyRThQkC7KU5k"), "a.tbz2!/n.txt (line 2): github-token ghp_***"},
		{"level two", "a.zip", zipBytes(t, "b.tar.gz", string(gzipBytes(t, tarBytes(t, "n.txt", text)))), "a.zip!/b.tar.gz!/n.txt (line 2): github-token ghp_***"},
		{"level three", "0.tar", tarBytes(t, "a.zip", string(zipBytes(t, "b.tar.gz", string(gzipBytes(t, tarBytes(t, "n.txt", text)))))),
			"0.tar!/a.zip!/b.tar.gz!/n.txt (line 2): github-token ghp_***"},
		{"plain file", "n.txt", []byte(text), "n.txt (line 2): github-token ghp_***"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, tt.file, tt.data)
			problems, err := RedactPass(context.Background(), dir)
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
	_, err := RedactPass(context.Background(), dir)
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
	_, err := RedactPass(context.Background(), dir)
	var se *SecretError
	require.ErrorAs(t, err, &se)
	require.Len(t, se.Findings, 3, "%v", se.Findings)
	assert.Regexp(t, `^a\.zip \(line \d+\): github-token ghp_\*\*\*$`, se.Findings[0])
	assert.Equal(t, []string{"a.zip!/0.txt (line 1): github-token ghp_***", "a.zip!/8.txt (line 1): github-token ghp_***"}, se.Findings[1:])
}

func TestRedactPassEscapesNamesInFindings(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.zip", zipBytes(t, "x\x1b[2J\ny.txt", strings.Repeat("a", 100)+" "+plantedToken+"\n"))
	_, err := RedactPass(context.Background(), dir)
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
	problems, err := RedactPass(context.Background(), dir)
	require.NoError(t, err)
	assert.Equal(t, []ScanProblem{
		{Kind: plan.NoticeUnscannedArchive, Path: "c.zip", Reason: "contains version control metadata"},
		{Kind: plan.NoticeUnscannedArchive, Path: "harness/a.tar.xz", Reason: "unsupported format xz"},
		{Kind: plan.NoticeUnscannedArchive, Path: "harness/b.zip", Reason: "damaged"},
	}, problems)
	assert.Equal(t, "unscanned-archive: c.zip: contains version control metadata; its content was not checked completely for credentials", problems[0].Notice())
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
	want := "unscanned-archive: harness/skill/data.tar.xz: unsupported format xz; its content was not checked completely for credentials"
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
		if _, err := RedactPass(context.Background(), dir); err != nil {
			b.Fatal(err)
		}
	}
}

// One budget covers all archives of a scan (FR-009), and a file that did not
// change since the scan before costs nothing.
func TestRedactorSharesTheBudgetAndRemembersFiles(t *testing.T) {
	dir := t.TempDir()
	text := strings.Repeat("some text\n", 60)
	writeFile(t, dir, "1.zip", zipBytes(t, "a.txt", text))
	writeFile(t, dir, "2.zip", zipBytes(t, "a.txt", text))
	r := newRedactor()
	assert.Equal(t, budget{expand: 2 << 30, yaml: 4 << 20}, r.budget)
	r.budget.expand = 1000
	problems, err := r.pass(context.Background(), dir)
	require.NoError(t, err)
	want := []ScanProblem{{Kind: plan.NoticeUnscannedArchive, Path: "2.zip", Reason: "over the limit of 2 GiB of expanded content in one scan"}}
	assert.Equal(t, want, problems)

	r.budget.expand = 0
	problems, err = r.pass(context.Background(), dir)
	require.NoError(t, err)
	assert.Equal(t, want, problems, "no archive is expanded again")
	writeFile(t, dir, "1.zip", zipBytes(t, "a.txt", "use "+plantedToken+"\n"))
	r.budget.expand = 1000
	for range 2 {
		_, err = r.pass(context.Background(), dir)
		assert.ErrorContains(t, err, "1.zip!/a.txt (line 1): github-token", "a changed file is scanned, and one with a finding every time")
	}
}

// An interrupt does not wait for the file that is scanned at the moment.
// Reading a pipe that nobody writes to never ends.
func TestRedactPassStopsWhenInterrupted(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, syscall.Mkfifo(filepath.Join(dir, "endless"), 0o644))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := RedactPass(ctx, dir)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

// The time of a scan must not grow with the square of the findings, and a
// deeply nested document must not stall it.
func TestRedactPassTime(t *testing.T) {
	dir := t.TempDir()
	const n = 60000
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "password=Abcdef%08d\n", i)
	}
	writeFile(t, dir, "a.txt.gz", gzipBytes(t, []byte(b.String())))
	start := time.Now()
	_, err := RedactPass(context.Background(), dir)
	var se *SecretError
	require.ErrorAs(t, err, &se)
	assert.Len(t, se.Findings, maxFindings+1)
	assert.Contains(t, se.Findings, fmt.Sprintf("a.txt.gz: at least %d more credentials", maxPartHits-maxFindings))

	dir = t.TempDir()
	writeFile(t, dir, "deep.yaml", []byte(strings.Repeat("[", 60000)+strings.Repeat("]", 60000)))
	writeFile(t, dir, "quoted.yaml", []byte(strings.Repeat(`["]",`, 60000)+"x"+strings.Repeat("]", 60000)))
	writeFile(t, dir, "list.yaml", []byte(strings.Repeat("- ", 60000)+"x\n"))
	// Unique keys, so that only the size keeps the parser away.
	b.Reset()
	keys := 0
	for ; b.Len() <= maxYAMLSize; keys++ {
		fmt.Fprintf(&b, "key%d: value\n", keys)
	}
	writeFile(t, dir, "long.yaml", []byte(b.String()+"api_token: "+plantedToken+"\n"))
	problems, err := RedactPass(context.Background(), dir)
	require.ErrorAs(t, err, &se)
	assert.Equal(t, []string{fmt.Sprintf("long.yaml (line %d): github-token ghp_***", keys+1)}, se.Findings, "no key path: the file was not parsed")
	assert.Len(t, problems, 4, "every file above a limit is reported")
	assert.Less(t, time.Since(start), testutil.TimeLimit(20*time.Second))
}

func TestDeepYAML(t *testing.T) {
	for _, marker := range []string{"- ", "-  ", "-\t", "? ", "- ? ", "[", "{"} {
		assert.True(t, deepYAML([]byte("a:\n  "+strings.Repeat(marker, maxYAMLDepth+1)+"x\n")), "%q", marker)
		assert.False(t, deepYAML([]byte("a:\n  "+strings.Repeat(marker, 100)+"x\n")), "%q", marker)
	}
	assert.False(t, deepYAML([]byte(strings.Repeat("- item - with dashes\n", 2*maxYAMLDepth))), "a long flat list")
}

// A name is as much content as the text of a file.
func TestRedactPassHidesCredentialsInNames(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.tgz", gzipBytes(t, tarBytes(t, "cache/"+plantedToken+"/x.txt", "x\n")))
	writeFile(t, dir, "b.zip", zipBytes(t, "page.html?access_token=aB3dE5gH7jK9mN1p", strings.Repeat("a", 100)+" "+plantedToken+"\n"))
	writeFile(t, dir, plantedToken+".txt", []byte("use "+plantedToken+"\n"))
	writeFile(t, dir, plantedToken+".xz", []byte("\xfd7zXZ\x00rest"))
	writeFile(t, dir, "k.yaml", []byte("\""+plantedToken+" token\": aB3dE5gH7jK9mN1p\n"))
	var many strings.Builder
	for i := range maxFindings + 1 {
		fmt.Fprintf(&many, "password=Abcdef%08d\n", i)
	}
	writeFile(t, dir, plantedToken+".log", []byte(many.String()))
	problems, err := RedactPass(context.Background(), dir)
	var se *SecretError
	require.ErrorAs(t, err, &se)
	joined := strings.Join(se.Findings, "\n")
	assert.Contains(t, joined, "a.tgz!/cache/${SANDCAST_SECRET_1}/x.txt (line 1): github-token ghp_***")
	assert.Contains(t, joined, "b.zip!/page.html?access_token=${SANDCAST_SECRET_1} (line 1): github-token ghp_***")
	assert.Contains(t, joined, "${SANDCAST_SECRET_1}.txt (line 1): github-token ghp_***")
	assert.Contains(t, joined, `k.yaml ["${SANDCAST_SECRET_1} token"] (line 1): secret-key-value ${SANDCAST_SECRET_1} token: ***`)
	assert.Contains(t, joined, "${SANDCAST_SECRET_1}.log: 1 more credentials")
	assert.NotContains(t, joined, plantedToken)
	assert.NotContains(t, joined, "aB3dE5gH7jK9mN1p")
	require.Len(t, problems, 1)
	assert.Equal(t, "unscanned-archive: ${SANDCAST_SECRET_1}.xz: unsupported format xz; its content was not checked completely for credentials", problems[0].Notice())
}

// YAML above a limit of the parser is scanned as text, which can miss a
// secret, so the build says so.
func TestRedactPassReportsYAMLScannedAsText(t *testing.T) {
	block := "db:\n  password: |\n    Xk9vQ2mP7sL4wR8tZ1nB\n"
	brackets := "x: '" + strings.Repeat("[", maxYAMLDepth+1) + "'\n"
	scan := func(r *redactor, name string, data []byte) ([]ScanProblem, error) {
		dir := t.TempDir()
		writeFile(t, dir, name, data)
		return r.pass(context.Background(), dir)
	}
	problems, err := scan(newRedactor(), "a.yaml", []byte(block))
	require.ErrorContains(t, err, "a.yaml db.password (line 3)")
	assert.Empty(t, problems)

	problems, err = scan(newRedactor(), "a.yaml", []byte(block+brackets))
	require.NoError(t, err, "the text scan does not find it")
	require.Len(t, problems, 1)
	assert.Equal(t, "yaml-as-text: a.yaml: YAML above a limit of the parser; scanned as text only, which does not find a secret on the line after its key", problems[0].Notice())

	problems, err = scan(newRedactor(), "a.zip", zipBytes(t, "a.yaml", block+brackets))
	require.NoError(t, err)
	assert.Equal(t, []ScanProblem{{Kind: plan.NoticeYAMLAsText, Path: "a.zip", Reason: "1 YAML file(s) in the archive above a limit of the parser"}}, problems)

	// All YAML in the archives of one scan shares a budget; a file in the
	// directory itself does not count, and neither does the header of an
	// entry in a compressed tar.
	r := newRedactor()
	r.budget.yaml = len(block)
	dir := t.TempDir()
	writeFile(t, dir, "0.yaml", []byte("a: b\n"))
	writeFile(t, dir, "a.tgz", gzipBytes(t, tarBytes(t, "a.yaml", block)))
	writeFile(t, dir, "b.zip", zipBytes(t, "a.yaml", block))
	writeFile(t, dir, "c.zip", zipBytes(t, "a.yaml", block))
	problems, err = r.pass(context.Background(), dir)
	var se *SecretError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, []string{"a.tgz!/a.yaml db.password (line 3): secret-key-value password: ***"}, se.Findings)
	const late = "1 YAML file(s) in the archive after the first 4 MiB of YAML in archives"
	assert.Equal(t, []ScanProblem{{Kind: plan.NoticeYAMLAsText, Path: "b.zip", Reason: late}, {Kind: plan.NoticeYAMLAsText, Path: "c.zip", Reason: late}}, problems)
}

// A user can tell a slow scan from a hang, and which file it is about.
func TestRedactPassNamesASlowFile(t *testing.T) {
	defer func(d time.Duration) { slowScan = d }(slowScan)
	assert.Equal(t, 10*time.Second, slowScan)
	slowScan = time.Millisecond
	dir := t.TempDir()
	writeFile(t, dir, "big.txt", []byte(strings.Repeat("some words without a credential\n", 1<<18)))
	r := newRedactor()
	var slow []string
	r.slow = func(p string) { slow = append(slow, p) }
	_, err := r.pass(context.Background(), dir)
	require.NoError(t, err)
	assert.Equal(t, []string{"big.txt"}, slow)

	// Reading the pipe takes long, but the scan of the file before it is over.
	slowScan = 200 * time.Millisecond
	dir = t.TempDir()
	writeFile(t, dir, "a.txt", []byte("text\n"))
	pipe := filepath.Join(dir, "b")
	require.NoError(t, syscall.Mkfifo(pipe, 0o644))
	wait := 3 * slowScan
	go func() {
		if f, err := os.OpenFile(pipe, os.O_WRONLY, 0); err == nil {
			time.Sleep(wait)
			_ = f.Close()
		}
	}()
	slow = nil
	_, err = r.pass(context.Background(), dir)
	require.NoError(t, err)
	assert.Empty(t, slow)
}

// The build prints the notice and does not report it as a result.
func TestRunNamesASlowFile(t *testing.T) {
	defer func(d time.Duration) { slowScan = d }(slowScan)
	slowScan = time.Millisecond
	eng := fakeEngine()
	o := testOptions(t, eng)
	src := t.TempDir()
	writeFile(t, src, plantedToken, []byte(strings.Repeat("some words without a credential\n", 1<<18)))
	o.Plan.Harnesses = []plan.Harness{{Name: "claude-code", Component: "go", FragmentName: "70-harness/claude-code", Files: []plan.ContextFile{{Path: "harness/skill", Source: src}}}}
	var notices []string
	o.Notify = func(n string) { notices = append(notices, n) }
	res, err := Run(context.Background(), o)
	require.NoError(t, err)
	assert.Contains(t, notices, "slow-scan: harness/skill/${SANDCAST_SECRET_1}: its scan for credentials takes longer than 1ms")
	assert.Empty(t, res.Notices)
}

// The scan of a file ends when it has seen enough credentials.
func TestScanFileBoundsTheFindings(t *testing.T) {
	const part = maxPartHits - 100
	for name, tt := range map[string]struct {
		entries, lines, found int
		cut                   bool
	}{
		"below the limits": {3, part, 3 * part, false},
		"one large entry":  {1, 2 * maxPartHits, maxPartHits, true},
		"many entries":     {2 * maxFileHits / part, part, 12 * part, true},
	} {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		for i := range tt.entries {
			e, err := w.Create(fmt.Sprintf("%d.txt", i))
			require.NoError(t, err)
			_, err = e.Write([]byte(strings.Repeat("use "+plantedToken+"\n", tt.lines)))
			require.NoError(t, err)
		}
		require.NoError(t, w.Close())
		left := newRedactor().budget
		found, cut, problems := scanFile(context.Background(), "a.zip", buf.Bytes(), &left)
		assert.Equal(t, tt.cut, cut, name)
		assert.Len(t, found, tt.found, name)
		assert.Empty(t, problems, name)
	}
}

// The YAML scan has no limit of its own, so its hits are cut.
func TestScanFileManyCredentialsInYAML(t *testing.T) {
	var b strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&b, "a%d_token: aB3dE5gH%06d\n", i, i)
	}
	data := gzipBytes(t, tarBytes(t, "n.yaml", b.String()))
	left := newRedactor().budget
	found, cut, _ := scanFile(context.Background(), "a.tgz", data, &left)
	assert.True(t, cut)
	assert.Len(t, found, maxPartHits)
	assert.Equal(t, "a0_token", found[0].Path)
}

// A stored YAML file shows in the raw bytes of its archive too; the finding
// that names the entry is enough.
func TestRedactPassStoredYAML(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	e, err := w.CreateHeader(&zip.FileHeader{Name: "a.yaml", Method: zip.Store})
	require.NoError(t, err)
	_, err = e.Write([]byte("x: y\nenv:\n  GITHUB_TOKEN: " + plantedToken + "\n"))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	dir := t.TempDir()
	writeFile(t, dir, "a.zip", buf.Bytes())
	_, err = RedactPass(context.Background(), dir)
	var se *SecretError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, []string{"a.zip!/a.yaml env.GITHUB_TOKEN (line 3): github-token ghp_***"}, se.Findings)
}

// Look-alikes in a large file must not hide a credential behind them.
func TestRedactPassFindsACredentialBehindLookAlikes(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.css", []byte(strings.Repeat(".sk-folding-cube-animation {}\n", 2*maxPartHits)+"key sk-aB3dE5gH7jK9mN1pQ2rS4t\n"))
	_, err := RedactPass(context.Background(), dir)
	assert.ErrorContains(t, err, fmt.Sprintf("a.css (line %d): openai-api-key", 2*maxPartHits+1))
}
