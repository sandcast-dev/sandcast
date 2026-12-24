package probe

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

const (
	// entryLifetime is how long a cache entry lives after it was written.
	// Reading does not extend it: an image in daily use is probed again
	// after this time.
	entryLifetime = 30 * 24 * time.Hour
	// tempLifetime is the age from which a temporary file of
	// fsutil.AtomicWriteFile counts as left behind by an interrupted write.
	tempLifetime = 24 * time.Hour
	// firstFormat is the format whose directories carry no number.
	firstFormat = 1
	// imageName matches the name entryName returns.
	imageName = `[0-9a-f]{64}_[a-z0-9]+(?:-[A-Za-z0-9._-]+)+`
)

// The names the cache writes. prune touches nothing else.
var (
	formatDirPattern = regexp.MustCompile(`^(?:facts|checks)(?:-v([1-9][0-9]*))?$`)
	factsFilePattern = regexp.MustCompile(`^` + imageName + `\.json$`)
	checkDirPattern  = regexp.MustCompile(`^` + imageName + `$`)
	checkFilePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*-[0-9a-f]{12}\.json$`)
	tempFilePattern  = regexp.MustCompile(`^\.(.+)\.tmp-[0-9]+$`)
)

// prune removes what no later run needs: the directories of older cache
// formats, entries written more than entryLifetime before now, and temporary
// files of interrupted writes. It keeps directories of newer formats, which
// belong to a newer sandcast, and every name the cache does not write. It
// never follows a link and ignores every error, because another sandcast may
// remove the same entry and a stale entry does no harm.
func (c *Cache) prune(now time.Time) {
	root := c.root()
	if fi, err := os.Lstat(root); err != nil || !fi.IsDir() {
		return
	}
	for _, d := range readDir(root) {
		m := formatDirPattern.FindStringSubmatch(d.Name())
		if m == nil || !d.IsDir() {
			continue
		}
		version := firstFormat
		if m[1] != "" {
			var err error
			if version, err = strconv.Atoi(m[1]); err != nil {
				continue
			}
		}
		if version < FormatVersion {
			_ = os.RemoveAll(filepath.Join(root, d.Name()))
		}
	}
	pruneFiles(filepath.Join(root, factsDirName), factsFilePattern, now)
	checks := filepath.Join(root, checksDirName)
	if fi, err := os.Lstat(checks); err != nil || !fi.IsDir() {
		return
	}
	for _, d := range readDir(checks) {
		if !d.IsDir() || !checkDirPattern.MatchString(d.Name()) {
			continue
		}
		dir := filepath.Join(checks, d.Name())
		// A directory that was empty before may be one that another sandcast
		// is about to write to, so it stays until it is old as well.
		if pruneFiles(dir, checkFilePattern, now) || expired(d, now, entryLifetime) {
			// Remove fails for a directory that still has entries.
			_ = os.Remove(dir)
		}
	}
}

// pruneFiles removes the regular files in dir that match pattern and are
// older than entryLifetime, and the temporary files of such names that are
// older than tempLifetime. It reports whether it removed any.
func pruneFiles(dir string, pattern *regexp.Regexp, now time.Time) bool {
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return false
	}
	removed := false
	for _, f := range readDir(dir) {
		if !f.Type().IsRegular() {
			continue
		}
		lifetime := entryLifetime
		if !pattern.MatchString(f.Name()) {
			m := tempFilePattern.FindStringSubmatch(f.Name())
			if m == nil || !pattern.MatchString(m[1]) {
				continue
			}
			lifetime = tempLifetime
		}
		if expired(f, now, lifetime) && os.Remove(filepath.Join(dir, f.Name())) == nil {
			removed = true
		}
	}
	return removed
}

// expired reports whether d was written more than lifetime before now. Every
// entry is written once and renamed into place, so its modification time is
// the time of the probe.
func expired(d os.DirEntry, now time.Time, lifetime time.Duration) bool {
	fi, err := d.Info()
	return err == nil && now.Sub(fi.ModTime()) > lifetime
}

func readDir(dir string) []os.DirEntry {
	list, _ := os.ReadDir(dir)
	return list
}
