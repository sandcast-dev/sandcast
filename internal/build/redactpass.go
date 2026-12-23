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
	"time"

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

// ScanProblem is one reason why a file was not scanned completely.
type ScanProblem struct {
	// Kind is the kind of the notice: plan.NoticeUnscannedArchive or
	// plan.NoticeYAMLAsText.
	Kind string
	// Path is the file, relative to the scanned directory. For a problem
	// inside an archive it is the outermost archive.
	Path string
	// Reason is one of the reasons of package archive, or says which YAML was
	// scanned as text.
	Reason string
}

// Notice returns the notice for the report. A path can hold a credential
// like any other text.
func (p ScanProblem) Notice() string {
	what := "its content was not checked completely for credentials"
	if p.Kind == plan.NoticeYAMLAsText {
		what = "scanned as text only, which does not find a secret on the line after its key"
	}
	return plan.Notice(p.Kind, hideSecrets(p.Path), p.Reason+"; "+what)
}

// hideSecrets replaces every credential in a text that a message quotes: the
// path of a file, an archive entry, a key or an error of the engine.
func hideSecrets(text string) string {
	out, _ := redact.Replace(text)
	return out
}

// finding is one credential in a file or in an entry of an archive.
type finding struct {
	redact.Hit
	// entry is the path inside the archive, "" for the file itself.
	entry string
}

// text renders the finding with its place in file. Names from an archive or
// a staged directory can hold anything, so credentials in them are replaced
// and control characters are escaped.
func (f finding) text(file string) string {
	loc := file
	if f.entry != "" {
		loc += archive.Separator + f.entry
	}
	if f.Path != "" {
		loc += " " + f.Path
	}
	loc = hideSecrets(loc)
	if f.Line > 0 {
		loc += fmt.Sprintf(" (line %d)", f.Line)
	}
	return safetext.Escape(fmt.Sprintf("%s: %s %s", loc, f.Kind, hideSecrets(f.Excerpt)))
}

// RedactPass scans every file under dir (the Containerfiles, the plan, the
// adapted profiles, mise files, the shell configuration, harness files and
// build.log) and fails with a SecretError that names the file and key path
// of every hit (R-18). It looks into archives and returns, sorted, the files
// it could not scan completely, also next to a SecretError. Entries named in
// skip (top-level files or directories) are not scanned. When ctx is
// cancelled, it returns the error of ctx at once.
func RedactPass(ctx context.Context, dir string, skip ...string) ([]ScanProblem, error) {
	return newRedactor().pass(ctx, dir, skip...)
}

// redactor runs the scans of one build. It remembers the files without a
// finding, so a later scan reads a file that did not change, but does not
// expand and examine it again.
type redactor struct {
	// clean holds the problems per file, by a hash of its path and content.
	clean map[[sha256.Size]byte][]ScanProblem
	// budget is what one scan may spend.
	budget budget
	// slow gets the path of a file whose scan takes longer than slowScan.
	// It may be nil.
	slow func(path string)
}

// slowScan is when a scan of one file is reported, so that a user can tell it
// from a hang.
var slowScan = 10 * time.Second

// budget is what a scan may still spend on archives.
type budget struct {
	// expand is the size of the expanded content.
	expand int64
	// yaml is the size of the YAML in archives that is parsed. Parsing takes
	// seconds per MiB; the rest is scanned as text.
	yaml int
}

// maxFindings is the number of findings of one file that are listed. One is
// enough to stop a build. The scan of a file looks for maxPartHits in the
// file and in each entry of an archive, and ends after maxFileHits, so that a
// file full of credentials does not fill the memory.
const (
	maxFindings = 100
	maxPartHits = 1000
	maxFileHits = 10 * maxPartHits
)

func newRedactor() *redactor {
	return &redactor{clean: map[[sha256.Size]byte][]ScanProblem{}, budget: budget{expand: archive.MaxTotal, yaml: maxArchivedYAML}}
}

// pass is RedactPass. The scan of one large file cannot be interrupted, so
// pass does not wait for it when ctx is cancelled: the scan only reads, and
// it ends at the next file or archive entry. The redactor must not be used
// again then.
func (r *redactor) pass(ctx context.Context, dir string, skip ...string) ([]ScanProblem, error) {
	type result struct {
		problems []ScanProblem
		err      error
	}
	ch := make(chan result, 1)
	slow := make(chan string, 16)
	report := func(path string) {
		if r.slow != nil {
			r.slow(path)
		}
	}
	go func() {
		problems, err := r.scan(ctx, dir, slow, skip...)
		ch <- result{problems, err}
	}()
	for {
		select {
		case <-ctx.Done():
		case path := <-slow:
			report(path)
			continue
		case res := <-ch:
			for len(slow) > 0 {
				report(<-slow)
			}
			if ctx.Err() == nil {
				return res.problems, res.err
			}
		}
		return nil, fmt.Errorf("redaction pass: %w", ctx.Err())
	}
}

// scan is pass without the wait. slow gets the path of every file whose scan
// takes long.
func (r *redactor) scan(ctx context.Context, dir string, slow chan<- string, skip ...string) ([]ScanProblem, error) {
	var findings []string
	var problems []ScanProblem
	left := r.budget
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
		open, known := r.clean[key]
		if !known {
			var found []finding
			var cut bool
			timer := time.AfterFunc(slowScan, func() {
				select {
				case slow <- rel:
				default:
				}
			})
			found, cut, open = scanFile(ctx, rel, data, &left)
			timer.Stop()
			for i, f := range found {
				if i == maxFindings {
					atLeast := ""
					if cut {
						atLeast = "at least "
					}
					findings = append(findings, safetext.Escape(fmt.Sprintf("%s: %s%d more credentials", hideSecrets(rel), atLeast, len(found)-i)))
					break
				}
				findings = append(findings, f.text(rel))
			}
			if len(found) == 0 && ctx.Err() == nil {
				r.clean[key] = open
			}
		}
		problems = append(problems, open...)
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
	// id is the placeholder of the secret, "" when the text scan of the same
	// content does not find it.
	id string
}

// scanFile scans the raw bytes of a file, which cover the names and comments
// of an archive, and then the entries of an archive with the same rules.
// left is what the scan may still spend. The second result is true when the
// file holds more credentials than the findings name.
func scanFile(ctx context.Context, name string, data []byte, left *budget) ([]finding, bool, []ScanProblem) {
	var found []scanned
	cut := false
	// The YAML files that are scanned as text, by the reason.
	above, late := map[string]bool{}, map[string]bool{}
	secrets := redact.NewReplacer(1)
	add := func(entry, name string, content []byte, header bool) {
		if len(found) >= maxFileHits {
			cut = true
			return
		}
		parse := isYAML(name) && !header
		switch {
		case !parse:
		case len(content) > maxYAMLSize || deepYAML(content):
			above[entry], parse = true, false
		case entry == "":
		case len(content) > left.yaml:
			late[entry], parse = true, false
		default:
			left.yaml -= len(content)
		}
		if parse {
			if hits, err := redact.ScanYAML(content); err == nil {
				if len(hits) > maxPartHits {
					hits, cut = hits[:maxPartHits], true
				}
				if len(hits) > 0 {
					found = append(found, withIDs(entry, hits, secrets.Scan(string(content), maxPartHits))...)
				}
				return
			}
		}
		// The same secret gets the same placeholder in every part.
		hits := secrets.Scan(string(content), maxPartHits)
		cut = cut || len(hits) >= maxPartHits
		for _, h := range hits {
			found = append(found, scanned{finding{Hit: h, entry: entry}, h.Placeholder})
		}
	}
	add("", name, data, false)
	var problems []ScanProblem
	for _, why := range archive.Walk(ctx, name, data, archive.DefaultLimits, &left.expand, func(entry string, content []byte, header bool) {
		add(entry, entry, content, header)
	}) {
		problems = append(problems, ScanProblem{Kind: plan.NoticeUnscannedArchive, Path: name, Reason: why})
	}
	asText := func(why string) {
		problems = append(problems, ScanProblem{Kind: plan.NoticeYAMLAsText, Path: name, Reason: why})
	}
	if above[""] {
		asText("YAML above a limit of the parser")
		delete(above, "")
	}
	if n := len(above); n > 0 {
		asText(fmt.Sprintf("%d YAML file(s) in the archive above a limit of the parser", n))
	}
	if n := len(late); n > 0 {
		asText(fmt.Sprintf("%d YAML file(s) in the archive after the first %d MiB of YAML in archives", n, maxArchivedYAML>>20))
	}
	// An entry that is stored without compression shows in the raw bytes of
	// its archive as well; the finding that names the entry is enough.
	type place struct{ entry, kind, excerpt, id string }
	inside := map[place]bool{}
	for _, f := range found {
		// Every archive around the entry, the outermost one with the name "".
		for around := f.entry; around != ""; {
			around = around[:max(0, strings.LastIndex(around, archive.Separator))]
			if f.id != "" {
				inside[place{around, f.Kind, f.Excerpt, f.id}] = true
			}
		}
	}
	var out []finding
	for _, f := range found {
		if !inside[place{f.entry, f.Kind, f.Excerpt, f.id}] {
			out = append(out, f.finding)
		}
	}
	return out, cut, problems
}

// withIDs returns the hits of the YAML scan of an entry, each with the
// placeholder of the hit of the text scan on the same line.
func withIDs(entry string, hits, text []redact.Hit) []scanned {
	type place struct {
		line int
		kind string
	}
	ids := map[place][]string{}
	for _, h := range text {
		at := place{h.Line, h.Kind}
		ids[at] = append(ids[at], h.Placeholder)
	}
	out := make([]scanned, 0, len(hits))
	for _, h := range hits {
		s := scanned{finding: finding{Hit: h, entry: entry}}
		at := place{h.Line, h.Kind}
		if list := ids[at]; len(list) > 0 {
			s.id, ids[at] = list[0], list[1:]
		}
		out = append(out, s)
	}
	return out
}

// The YAML parser takes a time that grows with the square of the size and of
// the nesting depth of a document. Above these limits, which are far beyond
// any configuration file, YAML is scanned as text and reported, because the
// text scan does not find a secret on the line after its key.
const (
	maxYAMLSize  = 1 << 20
	maxYAMLDepth = 5000
	// maxArchivedYAML is the size of the YAML in archives that one scan
	// parses.
	maxArchivedYAML = 4 << 20
)

// isYAML reports whether a file is scanned by its YAML values and not as
// text.
func isYAML(name string) bool {
	ext := path.Ext(name)
	return ext == ".yaml" || ext == ".yml"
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
