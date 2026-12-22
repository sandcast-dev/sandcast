package probe

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/engine"
	"github.com/rhuss/sandcast/internal/engine/enginetest"
)

var pruneNow = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

const day = 24 * time.Hour

// pruneEntry returns the name of a cache entry for the image number n.
func pruneEntry(n int) string { return fmt.Sprintf("%064x_linux-arm64", n) }

// put writes a file below the probe directory of c with the given age.
func put(t *testing.T, c *Cache, rel string, age time.Duration) string {
	t.Helper()
	path := filepath.Join(c.root(), filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("{}"), 0o644))
	require.NoError(t, os.Chtimes(path, pruneNow.Add(-age), pruneNow.Add(-age)))
	return path
}

// listing returns every path below the probe directory of c, sorted.
func listing(t *testing.T, c *Cache) []string {
	t.Helper()
	var out []string
	require.NoError(t, filepath.WalkDir(c.root(), func(p string, _ os.DirEntry, err error) error {
		if rel, _ := filepath.Rel(c.root(), p); rel != "." {
			out = append(out, rel)
		}
		return err
	}))
	return out
}

func TestPruneFormats(t *testing.T) {
	c := &Cache{Dir: t.TempDir()}
	for _, d := range []string{"facts", "checks", "facts-v2", "checks-v3", fmt.Sprintf("facts-v%d", FormatVersion-1)} {
		put(t, c, d+"/"+pruneEntry(1)+".json", 0)
	}
	put(t, c, "checks-v1/"+pruneEntry(1)+"/go-0123456789ab.json", 0)
	newer := fmt.Sprintf("facts-v%d", FormatVersion+1)
	keep := []string{
		put(t, c, newer+"/"+pruneEntry(1)+".json", 400*day),
		put(t, c, factsDirName+"/"+pruneEntry(1)+".json", 0),
		put(t, c, "facts-old/x.json", 400*day),
		put(t, c, "notes-v1/x.json", 400*day),
		put(t, c, "facts-v3x/x.json", 400*day),
		put(t, c, "facts-v0", 400*day), // a file, not a directory
		put(t, c, "README", 400*day),
	}
	c.prune(pruneNow)
	for _, p := range keep {
		assert.FileExists(t, p)
	}
	assert.Len(t, listing(t, c), len(keep)+5, "only the kept files and their directories are left: %v", listing(t, c))
}

func TestPruneAge(t *testing.T) {
	c := &Cache{Dir: t.TempDir()}
	facts := func(n int) string { return factsDirName + "/" + pruneEntry(n) + ".json" }
	check := func(n int, name string) string {
		return checksDirName + "/" + pruneEntry(n) + "/" + name + "-0123456789ab.json"
	}
	gone := []string{
		put(t, c, facts(1), 30*day+time.Minute),
		put(t, c, check(1, "go"), 31*day),
		put(t, c, check(2, "go"), 31*day),
		put(t, c, factsDirName+"/."+pruneEntry(1)+".json.tmp-12345", day+time.Minute),
		put(t, c, checksDirName+"/"+pruneEntry(2)+"/.go-0123456789ab.json.tmp-9", 2*day),
	}
	keep := []string{
		put(t, c, facts(2), 30*day-time.Minute),
		put(t, c, check(2, "node"), 29*day),
		put(t, c, factsDirName+"/."+pruneEntry(1)+".json.tmp-777", day-time.Minute),
		// Foreign names stay whatever their age.
		put(t, c, factsDirName+"/notes.json", 400*day),
		put(t, c, factsDirName+"/.gitignore", 400*day),
		put(t, c, factsDirName+"/.x.tmp-1", 400*day),
		put(t, c, checksDirName+"/README", 400*day),
		put(t, c, checksDirName+"/other/go-0123456789ab.json", 400*day),
		put(t, c, checksDirName+"/"+pruneEntry(2)+"/my notes.json", 400*day),
	}
	c.prune(pruneNow)
	for _, p := range gone {
		assert.NoFileExists(t, p)
	}
	for _, p := range keep {
		assert.FileExists(t, p)
	}
	assert.NoDirExists(t, filepath.Join(c.root(), checksDirName, pruneEntry(1)), "a check directory without entries goes too")
}

func TestPruneNeverFollowsLinks(t *testing.T) {
	c := &Cache{Dir: t.TempDir()}
	outside := t.TempDir()
	target := filepath.Join(outside, pruneEntry(1)+".json")
	require.NoError(t, os.WriteFile(target, []byte("{}"), 0o644))
	require.NoError(t, os.Mkdir(filepath.Join(outside, pruneEntry(1)), 0o755))
	inDir := filepath.Join(outside, pruneEntry(1), "go-0123456789ab.json")
	require.NoError(t, os.WriteFile(inDir, []byte("{}"), 0o644))
	old := pruneNow.Add(-400 * day)
	for _, p := range []string{target, inDir} {
		require.NoError(t, os.Chtimes(p, old, old))
	}
	require.NoError(t, os.MkdirAll(filepath.Join(c.root(), factsDirName), 0o755))
	links := []string{"facts-v1", checksDirName, factsDirName + "/" + pruneEntry(1) + ".json"}
	require.NoError(t, os.Symlink(outside, filepath.Join(c.root(), links[0])))
	require.NoError(t, os.Symlink(outside, filepath.Join(c.root(), links[1])))
	require.NoError(t, os.Symlink(target, filepath.Join(c.root(), links[2])))
	c.prune(pruneNow.Add(400 * day))
	assert.FileExists(t, target)
	assert.FileExists(t, inDir)
	for _, l := range links {
		_, err := os.Lstat(filepath.Join(c.root(), l))
		assert.NoError(t, err, "%s stays", l)
	}

	// A probe directory that is a link is left alone as a whole.
	linked := &Cache{Dir: t.TempDir()}
	require.NoError(t, os.MkdirAll(filepath.Join(outside, "facts"), 0o755))
	require.NoError(t, os.Symlink(outside, linked.root()))
	linked.prune(pruneNow)
	assert.DirExists(t, filepath.Join(outside, "facts"))
}

func TestPruneIgnoresErrors(t *testing.T) {
	(&Cache{Dir: filepath.Join(t.TempDir(), "missing")}).prune(pruneNow)
	if os.Getuid() == 0 {
		t.Skip("root writes to read-only directories")
	}
	c := &Cache{Dir: t.TempDir()}
	stuck := put(t, c, factsDirName+"/"+pruneEntry(1)+".json", 400*day)
	old := put(t, c, "checks-v1/"+pruneEntry(1)+"/go-0123456789ab.json", 0)
	dir := filepath.Dir(stuck)
	require.NoError(t, os.Chmod(dir, 0o555))
	defer func() { _ = os.Chmod(dir, 0o755) }()
	c.prune(pruneNow)
	assert.FileExists(t, stuck)
	assert.NoFileExists(t, old, "one failure does not stop the rest")
}

// TestProbePrunes checks when the cleaning runs: after a probe stored
// something, never on a cache hit, and without touching the recent entries of
// another project that pins another version of the same tool.
func TestProbePrunes(t *testing.T) {
	cache := &Cache{Dir: t.TempDir()}
	eng := &enginetest.Fake{Digests: map[string]string{"img": testDigest}, RunFunc: func(spec engine.RunSpec) ([]byte, []byte, error) {
		out := ""
		if strings.Contains(spec.Script, "os-release") {
			out = factsOutput
		}
		return []byte(out + `{"type":"check","key":"go","exit":0,"path":"","out":"go 1.25.1"}` + "\n"), nil, nil
	}}
	run := func(selector string) *Result {
		res, err := Probe(context.Background(), eng, "img", "linux/arm64", []Request{req("go", selector)}, Options{Cache: cache, Now: time.Now})
		require.NoError(t, err)
		return res
	}
	first := put(t, cache, "facts/"+pruneEntry(1)+".json", 0)
	require.True(t, run("1.25").ContainerStarted)
	assert.NoFileExists(t, first)

	again := put(t, cache, "facts/"+pruneEntry(1)+".json", 0)
	require.False(t, run("1.25").ContainerStarted)
	assert.FileExists(t, again, "a cache hit cleans nothing")

	require.True(t, run("1.24").ContainerStarted, "another project pins another version")
	assert.NoFileExists(t, again)
	assert.False(t, run("1.25").ContainerStarted, "the entry of the first project is still there")
	assert.False(t, run("1.24").ContainerStarted)
}

// Another sandcast may be about to write to an empty check directory.
func TestPruneKeepsAFreshEmptyCheckDirectory(t *testing.T) {
	c := &Cache{Dir: t.TempDir()}
	dir := filepath.Join(c.root(), checksDirName, pruneEntry(1))
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.Chtimes(dir, pruneNow, pruneNow))
	c.prune(pruneNow)
	assert.DirExists(t, dir)
	require.NoError(t, os.Chtimes(dir, pruneNow.Add(-31*day), pruneNow.Add(-31*day)))
	c.prune(pruneNow)
	assert.NoDirExists(t, dir)
}
