package build

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/rhuss/sandcast/internal/archive"
	"github.com/rhuss/sandcast/internal/plan"
	"github.com/rhuss/sandcast/internal/redact"
	"github.com/rhuss/sandcast/internal/safetext"
)

// SecretError lists credential-shaped values found in build outputs.
type SecretError struct {
	Findings []string
}

func (e *SecretError) Error() string {
	return "credential-shaped values in build outputs (constitution IV):\n  " + strings.Join(e.Findings, "\n  ")
}

// ArchiveProblem is one reason why an archive was not scanned completely.
type ArchiveProblem struct {
	// Path is the archive, relative to the scanned directory. For a problem
	// of a nested archive it is the outermost one.
	Path string
	// Reason is one of the reasons of package archive.
	Reason string
}

// Notice returns the notice for the report.
func (p ArchiveProblem) Notice() string {
	return plan.Notice(plan.NoticeUnscannedArchive, p.Path, p.Reason+"; its content was not checked for credentials")
}

// finding is one credential in a file or in an entry of an archive.
type finding struct {
	redact.Hit
	// entry is the path inside the archive, "" for the file itself.
	entry string
}

// text renders the finding with its place in file. Names from an archive or
// a staged directory can hold anything, so control characters are escaped.
func (f finding) text(file string) string {
	loc := file
	if f.entry != "" {
		loc += archive.Separator + f.entry
	}
	if f.Path != "" {
		loc += " " + f.Path
	}
	if f.Line > 0 {
		loc += fmt.Sprintf(" (line %d)", f.Line)
	}
	return safetext.Escape(fmt.Sprintf("%s: %s %s", loc, f.Kind, f.Excerpt))
}

// RedactPass scans every file under dir (the Containerfiles, the plan, the
// adapted profiles, mise files, the shell configuration, harness files and
// build.log) and fails with a SecretError that names the file and key path
// of every hit (R-18). It looks into archives and returns, sorted, those it
// could not scan completely, also next to a SecretError. Entries named in
// skip (top-level files or directories) are not scanned. When ctx is
// cancelled, it returns the error of ctx at once.
func RedactPass(ctx context.Context, dir string, skip ...string) ([]ArchiveProblem, error) {
	return newRedactor().pass(ctx, dir, skip...)
}

// redactor runs the scans of one build. It remembers the files without a
// finding, so a later scan reads a file that did not change, but does not
// expand and examine it again.
type redactor struct {
	// clean holds the reasons of archive.Walk per file, by a hash of its
	// path and content.
	clean map[[sha256.Size]byte][]string
	// budget is the size of the expanded content of one scan.
	budget int64
}

// maxFindings is the number of findings of one file that are listed. One is
// enough to stop a build.
const maxFindings = 100

func newRedactor() *redactor {
	return &redactor{clean: map[[sha256.Size]byte][]string{}, budget: archive.MaxTotal}
}

// pass is RedactPass. The scan of one large file cannot be interrupted, so
// pass does not wait for it when ctx is cancelled: the scan only reads, and
// it ends at the next file or archive entry. The redactor must not be used
// again then.
func (r *redactor) pass(ctx context.Context, dir string, skip ...string) ([]ArchiveProblem, error) {
	type result struct {
		problems []ArchiveProblem
		err      error
	}
	ch := make(chan result, 1)
	go func() {
		problems, err := r.scan(ctx, dir, skip...)
		ch <- result{problems, err}
	}()
	select {
	case <-ctx.Done():
	case res := <-ch:
		if ctx.Err() == nil {
			return res.problems, res.err
		}
	}
	return nil, fmt.Errorf("redaction pass: %w", ctx.Err())
}

func (r *redactor) scan(ctx context.Context, dir string, skip ...string) ([]ArchiveProblem, error) {
	var findings []string
	var problems []ArchiveProblem
	total := r.budget
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("redaction pass: %w", err)
	}
	defer func() { _ = root.Close() }()
	fsys := root.FS()
	err = fs.WalkDir(fsys, ".", func(rel string, d fs.DirEntry, err error) error {
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			return err
		}
		top, _, _ := strings.Cut(rel, "/")
		if rel != "." && slices.Contains(skip, top) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		data, err := fs.ReadFile(fsys, rel)
		if err != nil {
			return err
		}
		h := sha256.New()
		_, _ = io.WriteString(h, rel+"\x00")
		_, _ = h.Write(data)
		key := [sha256.Size]byte(h.Sum(nil))
		reasons, known := r.clean[key]
		if !known {
			var found []finding
			found, reasons = scanFile(ctx, rel, data, &total)
			for i, f := range found {
				if i == maxFindings {
					findings = append(findings, safetext.Escape(fmt.Sprintf("%s: %d more credentials", rel, len(found)-i)))
					break
				}
				findings = append(findings, f.text(rel))
			}
			if len(found) == 0 && ctx.Err() == nil {
				r.clean[key] = reasons
			}
		}
		for _, why := range reasons {
			problems = append(problems, ArchiveProblem{Path: rel, Reason: why})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("redaction pass: %w", err)
	}
	if len(findings) > 0 {
		slices.Sort(findings)
		return problems, &SecretError{Findings: slices.Compact(findings)}
	}
	return problems, nil
}

// scanned is what the scan found in a file or in an entry of an archive.
type scanned struct {
	finding
	// ids are the placeholders of all secrets in the content.
	ids []string
}

// scanFile scans the raw bytes of a file, which cover the names and comments
// of an archive, and then the entries of an archive with the same rules.
// total is what the scan may still expand.
func scanFile(ctx context.Context, name string, data []byte, total *int64) ([]finding, []string) {
	var found []scanned
	secrets := redact.NewReplacer(1)
	add := func(entry, name string, content []byte) {
		hits := scanContent(name, content)
		if len(hits) == 0 {
			return
		}
		// The same secret gets the same placeholder in every part.
		_, same := secrets.Replace(string(content))
		ids := make([]string, 0, len(same))
		for _, h := range same {
			ids = append(ids, h.Placeholder)
		}
		if len(same) == len(hits) {
			for i := range hits {
				found = append(found, scanned{finding{Hit: hits[i], entry: entry}, ids[i : i+1]})
			}
			return
		}
		for _, h := range hits {
			found = append(found, scanned{finding{Hit: h, entry: entry}, ids})
		}
	}
	add("", name, data)
	reasons := archive.Walk(ctx, name, data, archive.DefaultLimits, total, func(entry string, content []byte) {
		add(entry, entry, content)
	})
	// An entry that is stored without compression shows in the raw bytes of
	// its archive as well; the finding that names the entry is enough.
	type place struct{ entry, kind, excerpt, id string }
	inside := map[place]bool{}
	for _, f := range found {
		// Every archive around the entry, the outermost one with the name "".
		for around := f.entry; around != ""; {
			around = around[:max(0, strings.LastIndex(around, archive.Separator))]
			for _, id := range f.ids {
				inside[place{around, f.Kind, f.Excerpt, id}] = true
			}
		}
	}
	var out []finding
	for _, f := range found {
		if len(f.ids) != 1 || !inside[place{f.entry, f.Kind, f.Excerpt, f.ids[0]}] {
			out = append(out, f.finding)
		}
	}
	return out, reasons
}

// The YAML parser takes a time that grows with the square of the size and of
// the nesting depth of a document. Above these limits, which are far beyond
// any configuration file, YAML is scanned as text.
const (
	maxYAMLSize  = 1 << 20
	maxYAMLDepth = 5000
)

// scanContent scans YAML by its values and any other content as text.
func scanContent(name string, data []byte) []redact.Hit {
	if ext := path.Ext(name); (ext == ".yaml" || ext == ".yml") && len(data) <= maxYAMLSize && !deepYAML(data) {
		if hits, err := redact.ScanYAML(data); err == nil {
			return hits
		}
	}
	return redact.Scan(string(data))
}

// deepYAML reports whether data could nest more than maxYAMLDepth deep. It
// counts the opening brackets only, because a closing one can be part of a
// string, and the list and key markers at the start of each line, whatever
// the space between them. Markers on lines of their own need a growing
// indentation, which maxYAMLSize bounds.
func deepYAML(data []byte) bool {
	if bytes.Count(data, []byte("["))+bytes.Count(data, []byte("{")) > maxYAMLDepth {
		return true
	}
	markers, start := 0, true
	for _, c := range data {
		switch {
		case c == '\n' || c == '\r':
			markers, start = 0, true
		case start && (c == '-' || c == '?'):
			if markers++; markers > maxYAMLDepth {
				return true
			}
		case c != ' ' && c != '\t':
			start = false
		}
	}
	return false
}
