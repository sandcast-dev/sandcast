package build

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/rhuss/sandcast/internal/archive"
	"github.com/rhuss/sandcast/internal/fsutil"
	"github.com/rhuss/sandcast/internal/plan"
	"github.com/rhuss/sandcast/internal/verify"
)

// scan runs the credential scan on the build directory and reports the files that
// it could not scan completely, each once per build. Files that did not
// change since the scan before are not examined again.
func (r *run) scan(ctx context.Context, skip ...string) error {
	problems, err := r.redactor.pass(ctx, r.Dir, skip...)
	for _, p := range problems {
		r.notice(p.Notice())
	}
	return err
}

// notice adds n to the notices of the build, once, and passes it on.
func (r *run) notice(n string) {
	if slices.Contains(r.res.Notices, n) {
		return
	}
	r.res.Notices = append(r.res.Notices, n)
	if r.Notify != nil {
		r.Notify(n)
	}
}

// prepareContext writes the Containerfile of pass 1 and everything it copies
// into the build directory.
func (r *run) prepareContext() error {
	text, err := Assemble(r.Plan)
	if err != nil {
		return err
	}
	return writeContext(r.Dir, r.Plan, text)
}

// scanContext scans the build context before anything reaches an image
// (SC-009); outputs of an earlier run are scanned after this build.
func (r *run) scanContext(ctx context.Context) error {
	return r.scan(ctx, LockFileName, BuildLogName, ProfilesDirName, verify.FileName, FinalContainerfileName)
}

// writeContext writes the Containerfile, the curated shell configuration,
// the session environment script and the harness files into the build
// context.
func writeContext(dir string, p *plan.Plan, containerfile string) error {
	if err := fsutil.AtomicWriteFile(filepath.Join(dir, ContainerfileName), []byte(containerfile), 0o644); err != nil {
		return err
	}
	shellDir := filepath.Join(dir, ShellContextDir)
	if err := os.RemoveAll(shellDir); err != nil {
		return err
	}
	if p.Shell.RCPath != "" {
		file := filepath.Join(dir, filepath.FromSlash(ShellContextFile(p.Shell.Program)))
		if err := fsutil.AtomicWriteFile(file, []byte(CuratedRC(p)), 0o644); err != nil {
			return err
		}
	}
	if NeedsSessionEnv(p) {
		file := filepath.Join(dir, filepath.FromSlash(SessionEnvContextFile))
		if err := fsutil.AtomicWriteFile(file, []byte(plan.SessionEnvScriptFor(p)), 0o644); err != nil {
			return err
		}
	}
	dotfilesDir := filepath.Join(dir, DotfileContextDir)
	if err := os.RemoveAll(dotfilesDir); err != nil {
		return err
	}
	for _, d := range p.Dotfiles {
		file := filepath.Join(dir, filepath.FromSlash(DotfileContextFile(d.RelocatedTo)))
		if err := fsutil.AtomicWriteFile(file, []byte(d.Content), 0o644); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(filepath.Join(dir, HarnessContextDir)); err != nil {
		return err
	}
	for _, h := range p.Harnesses {
		for _, f := range h.Files {
			if err := stageFile(dir, f); err != nil {
				return fmt.Errorf("harness %s: %w", h.Name, err)
			}
		}
	}
	return nil
}

// HarnessContextDir holds harness files in the build context.
const HarnessContextDir = "harness"

// stageFile copies a host file or directory into the build context, without
// version control metadata (archive.MetadataDirs): its history is
// compressed, so the credential scan cannot see into it, and the agent does
// not need it at runtime. The target must stay inside the context
// directory.
func stageFile(dir string, f plan.ContextFile) error {
	target := filepath.Join(dir, filepath.FromSlash(f.Path))
	if !fsutil.Within(dir, target) {
		return fmt.Errorf("context path %q leaves the build directory", f.Path)
	}
	fi, err := os.Stat(f.Source)
	if err != nil {
		return fmt.Errorf("stage %s: %w", f.Source, err)
	}
	// Modes are kept (plus read for everyone), so scripts stay executable
	// after COPY.
	if !fi.IsDir() {
		if err := regular(fi, f.Source); err != nil {
			return err
		}
		data, err := os.ReadFile(f.Source)
		if err != nil {
			return err
		}
		return fsutil.AtomicWriteFile(target, data, fi.Mode().Perm()|0o444)
	}
	root, err := os.OpenRoot(f.Source)
	if err != nil {
		return fmt.Errorf("stage %s: %w", f.Source, err)
	}
	defer func() { _ = root.Close() }()
	src := root.FS()
	return fs.WalkDir(src, ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if archive.MetadataDirs[d.Name()] && rel != "." {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(target, filepath.FromSlash(rel)), 0o755)
		}
		// Reading through the root follows symlinks that stay inside the
		// source directory and fails for any that leave it.
		info, err := fs.Stat(src, rel)
		if err != nil {
			return fmt.Errorf("stage %s: %s: %w", f.Source, rel, err)
		}
		if info.IsDir() {
			return fmt.Errorf("stage %s: %s is a symlink to a directory, which is not supported", f.Source, rel)
		}
		if err := regular(info, rel); err != nil {
			return fmt.Errorf("stage %s: %w", f.Source, err)
		}
		data, err := fs.ReadFile(src, rel)
		if err != nil {
			return fmt.Errorf("stage %s: %s: %w", f.Source, rel, err)
		}
		return fsutil.AtomicWriteFile(filepath.Join(target, filepath.FromSlash(rel)), data, info.Mode().Perm()|0o444)
	})
}

// regular refuses a named pipe, a socket or a device: reading one can wait
// forever or never end.
func regular(fi fs.FileInfo, name string) error {
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file (%s)", name, fi.Mode().Type())
	}
	return nil
}
