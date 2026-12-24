package capture

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/rhuss/sandcast/internal/component"
	"github.com/rhuss/sandcast/internal/proc"
)

// Proposal sources.
const (
	SourceProject = "project"
	SourceHost    = "host"
	SourceHarness = "harness"
	SourceAlways  = "always"
)

// MaxDepth limits how deep Match looks for ecosystem files.
const MaxDepth = 4

// alwaysSkipped are directories never searched for evidence.
var alwaysSkipped = []string{".git", ".sandcast", "node_modules", "vendor", ".venv", "venv", "target", "dist", "build", "__pycache__", ".tox", ".idea", ".vscode"}

// Proposal is one component capture proposes, with the evidence for it.
type Proposal struct {
	Key             string   `json:"key"`
	Name            string   `json:"name"`
	Source          string   `json:"source"`
	Evidence        []string `json:"evidence"`
	DetectedVersion string   `json:"detected_version,omitempty"`
	// PinnedVersions are the versions the project pins for the component's
	// mise tool, for project proposals only (FR-004). For go the highest
	// version comes first.
	PinnedVersions []PinnedVersion `json:"pinned_versions,omitempty"`
}

// Available is a component capture can offer as an optional addition.
type Available struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Tier string `json:"tier"`
}

// Result is the output of Match (sandcast components match --json).
type Result struct {
	Project   string      `json:"project"`
	Proposals []Proposal  `json:"proposals"`
	Available []Available `json:"available"`
	// Dotfiles are the host-home dotfiles from the bounded allowlist that the
	// user may confirm to bake (spec 003 US3). Empty unless host detection is
	// on and a home is known.
	Dotfiles []DotfileProposal `json:"dotfiles,omitempty"`
	// DotfileNotices explain each allowlist entry that was found but not
	// proposed (a credential-named file, a symlink leaving the home, a broken
	// symlink, a non-regular file), so the reason is not silently lost (spec
	// 003 Edge Cases).
	DotfileNotices []string `json:"dotfile_notices,omitempty"`
	// Notes name project files that could not be read for pinned versions,
	// as "<file>: <reason>" (FR-004).
	Notes []string `json:"notes"`
}

// Options control Match.
type Options struct {
	// Host enables host tool detection.
	Host bool
	// Home is the host home directory; when set with Host, Match proposes the
	// dotfile allowlist found there.
	Home string
	// Harnesses are the selected harness names.
	Harnesses []string
	// LookPath finds host tools; defaults to exec.LookPath.
	LookPath func(string) (string, error)
	// Version returns the first output line of "<bin> --version"; defaults
	// to running the binary with a short timeout.
	Version func(ctx context.Context, bin string) string
}

// Match evaluates every component's match conditions against the project
// tree and the host (FR-034, FR-035). The project walk respects the root
// .gitignore and skips dependency and build directories.
func Match(ctx context.Context, project string, comps []*component.Component, o Options) (*Result, error) {
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.Version == nil {
		o.Version = hostVersion
	}
	files, err := projectFiles(project)
	if err != nil {
		return nil, err
	}
	pins, notes := readPins(project, files)
	res := &Result{Project: project, Proposals: []Proposal{}, Available: []Available{}, Notes: []string{}}
	res.Notes = append(res.Notes, notes...)
	for _, c := range comps {
		p, ok := matchOne(ctx, c, files, o)
		if tool := miseTool(c); tool != "" {
			// A .tool-versions or mise.toml entry for the component's tool
			// is evidence on its own (R-09).
			for _, pin := range pins[tool] {
				if slices.Contains(declaringFiles, path.Base(pin.File)) && !slices.Contains(p.Evidence, pin.File) {
					p.Evidence = append(p.Evidence, pin.File)
					if p.Source == "" {
						p.Source = SourceProject
					}
					ok = true
				}
			}
			if p.Source == SourceProject {
				p.PinnedVersions = pins[tool]
			}
		}
		if ok {
			res.Proposals = append(res.Proposals, p)
			continue
		}
		res.Available = append(res.Available, Available{Key: c.Key, Name: c.Name, Tier: string(c.Tier)})
	}
	sort.Slice(res.Proposals, func(i, j int) bool { return res.Proposals[i].Key < res.Proposals[j].Key })
	sort.Slice(res.Available, func(i, j int) bool { return res.Available[i].Key < res.Available[j].Key })
	if o.Host && o.Home != "" {
		res.Dotfiles, res.DotfileNotices = ProposeDotfiles(o.Home)
	}
	return res, nil
}

func matchOne(ctx context.Context, c *component.Component, files []string, o Options) (Proposal, bool) {
	p := Proposal{Key: c.Key, Name: c.Name, Evidence: []string{}}
	if c.Match == nil {
		return p, false
	}
	m := c.Match
	for _, h := range m.Harnesses {
		if slices.Contains(o.Harnesses, h) {
			p.Source = SourceHarness
			p.Evidence = append(p.Evidence, "harness "+h+" selected")
		}
	}
	for _, glob := range m.Files {
		for _, f := range files {
			if globMatch(glob, f) {
				if p.Source == "" {
					p.Source = SourceProject
				}
				p.Evidence = append(p.Evidence, f)
			}
		}
	}
	if o.Host {
		for _, tool := range m.HostTools {
			// Only bare names are looked up, and only an absolute result
			// from the PATH search is run: a name with a separator would
			// make LookPath return a path relative to the current directory.
			if strings.ContainsAny(tool, `/\`) {
				continue
			}
			bin, err := o.LookPath(tool)
			if err != nil || !filepath.IsAbs(bin) {
				continue
			}
			v := component.ParseVersion(o.Version(ctx, bin))
			if p.DetectedVersion == "" {
				p.DetectedVersion = v
			}
			if p.Source == "" {
				p.Source = SourceHost
			}
			ev := "host: " + bin
			if v != "" {
				ev += " (" + v + ")"
			}
			p.Evidence = append(p.Evidence, ev)
		}
	}
	if m.Always {
		if p.Source == "" {
			p.Source = SourceAlways
		}
		p.Evidence = append(p.Evidence, "always included")
	}
	return p, p.Source != ""
}

// miseTool returns the mise tool name of c, "" for other installers.
func miseTool(c *component.Component) string {
	if c.Installer.Mise == nil {
		return ""
	}
	return c.Installer.Mise.Tool
}

// PinnedSummary is the pinned column of the match table: the first exact
// value, else the first value with its kind, else "". For go the first value
// is the highest directive across a go.work's modules and is the proposal
// even when it is not exact, so a lower exact pin never wins.
func (p Proposal) PinnedSummary() string {
	if len(p.PinnedVersions) == 0 {
		return ""
	}
	first := p.PinnedVersions[0]
	if p.Key == "go" {
		return pinLabel(first)
	}
	for _, v := range p.PinnedVersions {
		if v.Kind == PinExact {
			return v.Value
		}
	}
	return pinLabel(first)
}

func pinLabel(v PinnedVersion) string {
	if v.Kind == PinExact {
		return v.Value
	}
	return v.Value + " (" + v.Kind + ")"
}

// globMatch matches a component glob against a project-relative path. A
// glob without a slash matches the file name at any depth.
func globMatch(glob, rel string) bool {
	if !strings.Contains(glob, "/") {
		ok, _ := path.Match(glob, path.Base(rel))
		return ok
	}
	ok, _ := path.Match(glob, rel)
	return ok
}

// projectFiles lists project-relative file paths (forward slashes, sorted)
// up to MaxDepth, honouring the root .gitignore.
func projectFiles(root string) ([]string, error) {
	ignore := readGitignore(filepath.Join(root, ".gitignore"))
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrPermission) {
				return nil
			}
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if slices.Contains(alwaysSkipped, d.Name()) || ignore.match(rel, true) || strings.Count(rel, "/") >= MaxDepth {
				return filepath.SkipDir
			}
			return nil
		}
		if !ignore.match(rel, false) {
			out = append(out, rel)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan project %s: %w", root, err)
	}
	sort.Strings(out)
	return out, nil
}

type gitignore []string

func readGitignore(path string) gitignore {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	var pats gitignore
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}
		pats = append(pats, line)
	}
	return pats
}

// match implements the common .gitignore forms: name globs at any depth,
// anchored paths with a leading slash, directory-only patterns with a
// trailing slash, and leading "**/".
func (g gitignore) match(rel string, isDir bool) bool {
	for _, pat := range g {
		dirOnly := strings.HasSuffix(pat, "/")
		pat = strings.TrimSuffix(pat, "/")
		if dirOnly && !isDir {
			continue
		}
		pat = strings.TrimPrefix(pat, "**/")
		if strings.HasPrefix(pat, "/") || strings.Contains(pat, "/") {
			if ok, _ := path.Match(strings.TrimPrefix(pat, "/"), rel); ok {
				return true
			}
			continue
		}
		if ok, _ := path.Match(pat, path.Base(rel)); ok {
			return true
		}
	}
	return false
}

func hostVersion(ctx context.Context, bin string) string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var out bytes.Buffer
	cmd := proc.Command(ctx, proc.GraceShort, bin, "--version")
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := proc.Run(cmd); err != nil && out.Len() == 0 {
		return ""
	}
	first, _, _ := strings.Cut(out.String(), "\n")
	return strings.TrimSpace(first)
}
