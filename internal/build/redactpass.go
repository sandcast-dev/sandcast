package build

import (
	"context"
	"fmt"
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
// skip (top-level files or directories) are not scanned.
func RedactPass(dir string, skip ...string) ([]ArchiveProblem, error) {
	var findings []string
	var problems []ArchiveProblem
	total := int64(archive.MaxTotal)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("redaction pass: %w", err)
	}
	defer func() { _ = root.Close() }()
	fsys := root.FS()
	err = fs.WalkDir(fsys, ".", func(rel string, d fs.DirEntry, err error) error {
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
		found, reasons := scanFile(rel, data, &total)
		for _, f := range found {
			findings = append(findings, f.text(rel))
		}
		for _, r := range reasons {
			problems = append(problems, ArchiveProblem{Path: rel, Reason: r})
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
func scanFile(name string, data []byte, total *int64) ([]finding, []string) {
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
	reasons := archive.Walk(context.Background(), name, data, archive.DefaultLimits, total, func(entry string, content []byte) {
		add(entry, entry, content)
	})
	// An entry that is stored without compression shows in the raw bytes of
	// its archive as well; the finding that names the entry is enough.
	repeated := func(f scanned) bool {
		return slices.ContainsFunc(found, func(o scanned) bool {
			inside := o.entry != "" && f.entry == "" || f.entry != "" && strings.HasPrefix(o.entry, f.entry+archive.Separator)
			return inside && o.Kind == f.Kind && o.Excerpt == f.Excerpt && slices.Contains(o.ids, f.ids[0])
		})
	}
	var out []finding
	for _, f := range found {
		if len(f.ids) != 1 || !repeated(f) {
			out = append(out, f.finding)
		}
	}
	return out, reasons
}

// scanContent scans YAML by its values and any other content as text.
func scanContent(name string, data []byte) []redact.Hit {
	if ext := path.Ext(name); ext == ".yaml" || ext == ".yml" {
		if hits, err := redact.ScanYAML(data); err == nil {
			return hits
		}
	}
	return redact.Scan(string(data))
}
