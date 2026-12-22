package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/rhuss/sandcast/internal/engine"
	"github.com/rhuss/sandcast/internal/plan"
	"github.com/rhuss/sandcast/internal/profile"
)

// Build directory file names and image tags.
const (
	ContainerfileName      = "Containerfile"
	FinalContainerfileName = "Containerfile.final"
	BuildLogName           = "build.log"
	ProfilesDirName        = "profiles"
	// LockFileName is the build directory lock (see LockDir). It is empty,
	// never copied into an image, and git-ignored with the build directory.
	LockFileName = ".lock"
	// StageTag names a pass-1 image kept with KeepStage. While a build runs,
	// its stage carries a per-invocation tag, StageTag plus a random suffix.
	StageTag = "sandcast-stage"
	DebugTag = "sandcast-debug"
)

// Image labels written in pass 2 (contracts/adapted-profiles.schema.yaml).
const (
	LabelVersion       = "io.sandcast.version"
	LabelManifestName  = "io.sandcast.manifest-name"
	LabelProfilesPath  = "io.sandcast.profiles-path"
	LabelProfilesIndex = "io.sandcast.profiles-index"
)

// ErrBuildFailed marks a failed engine build; the CLI exits 1 and never
// retries (FR-027).
var ErrBuildFailed = errors.New("image build failed")

// ErrBuildRunning means another sandcast process holds the build directory.
var ErrBuildRunning = errors.New("another sandcast build is running")

// Options configure one build.
type Options struct {
	// Dir is build/<target>; plan outputs (plan.yaml, mise/, policy.yaml)
	// are already there.
	Dir string
	// Plan is the plan the image is built from.
	Plan *plan.Plan
	// Engine builds and runs images.
	Engine engine.Engine
	// Image is the image name without tag; Tag defaults to latest.
	Image, Tag string
	// ManifestName is recorded in a label and sanitized into the image
	// label of the adapted profile set.
	ManifestName string
	// Profiles is the resolved profile set (all tiers).
	Profiles profile.Set
	// NoCacheLayers disables the engine layer cache.
	NoCacheLayers bool
	// KeepStage keeps the pass-1 image under <image>:sandcast-stage.
	KeepStage bool
	// Push pushes the final image.
	Push bool
	// Progress receives the engine output while building (may be nil).
	Progress io.Writer
	// AfterResolve runs after the profile set is written, e.g. to write the
	// container target's allowed-domains file.
	AfterResolve func(set *profile.AdaptedSet) error
}

// Result describes a finished build.
type Result struct {
	Image         string                 `json:"image"`
	StageImage    string                 `json:"stage_image,omitempty"`
	Containerfile string                 `json:"containerfile"`
	BuildLog      string                 `json:"build_log"`
	Resolutions   []Resolution           `json:"resolutions"`
	Profiles      *profile.AdaptedSet    `json:"-"`
	Flagged       []profile.IndexProfile `json:"flagged"`
	// Pushed is true once the push of Image succeeded.
	Pushed bool `json:"pushed"`
	// Digest is the registry digest of the pushed manifest, when the engine
	// reported one.
	Digest string `json:"digest,omitempty"`
}

// Ref returns name:tag.
func (o Options) Ref() string {
	tag := tagOrLatest(o.Tag)
	return o.Image + ":" + tag
}

// run is the state the steps of one build share.
type run struct {
	Options
	res *Result
	// log receives the markers and the engine output: build.log and, when
	// asked, the progress writer.
	log io.Writer
	// logFile is build.log.
	logFile *os.File
	// stage is the per-invocation tag of the pass-1 image.
	stage string
}

// Run executes the steps of a build in order: it writes and scans the build
// context, builds pass 1 under a per-invocation stage tag, resolves binary
// paths and writes the adapted profile set, builds pass 2 from that stage
// with the profile set and the labels under the final tag (R-09), scans the
// outputs, and pushes when asked. A failure leaves the Containerfile and
// build.log in Dir, keeps a completed stage image as <image>:sandcast-debug,
// and is never retried. The caller holds the build lock of Dir (LockTarget)
// for the whole call; Run does not lock.
func Run(ctx context.Context, o Options) (*Result, error) {
	r := &run{Options: o, res: &Result{
		Image:         o.Ref(),
		Containerfile: filepath.Join(o.Dir, ContainerfileName),
		BuildLog:      filepath.Join(o.Dir, BuildLogName),
	}}
	if err := r.prepareContext(); err != nil {
		return nil, err
	}
	if err := r.scanContext(); err != nil {
		return r.res, err
	}
	// build.log is truncated in place, so a symlink there is refused rather
	// than followed: the engine output must never land outside Dir.
	logFile, err := openNoFollow(r.res.BuildLog, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, fmt.Errorf("create build log: %w", err)
	}
	defer func() { _ = logFile.Close() }()
	r.logFile, r.log = logFile, logFile
	if o.Progress != nil {
		r.log = io.MultiWriter(logFile, o.Progress)
	}

	if err := r.buildStage(ctx); err != nil {
		return r.res, err
	}
	labelJSON, err := r.adaptProfiles(ctx)
	if err != nil {
		return r.res, r.keepDebugImage(ctx, err)
	}
	if err := r.buildFinal(ctx, labelJSON); err != nil {
		return r.res, r.keepDebugImage(ctx, err)
	}
	r.cleanupStage(ctx)
	if err := r.scanOutputs(ctx); err != nil {
		return r.res, err
	}
	if o.Push {
		if err := r.push(ctx); err != nil {
			return r.res, err
		}
	}
	return r.res, nil
}

// LockDir takes an exclusive lock on dir/.lock without waiting, so that two
// sandcast processes never write one build directory or build one target
// at the same time. It fails with ErrBuildRunning while another process
// holds the lock. The returned function releases it; so does the end of the
// process. The file stays: removing it would let a later process lock a
// new file while an earlier one still holds the old. A symlink at .lock is
// refused, so the lock never creates a file outside dir. Most callers want
// LockTarget, which names the target in the error.
func LockDir(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("build lock: %w", err)
	}
	f, err := openNoFollow(filepath.Join(dir, LockFileName), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("build lock: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBuildRunning
		}
		return nil, fmt.Errorf("build lock %s: %w", f.Name(), err)
	}
	return func() { _ = f.Close() }, nil
}

// LockTarget takes the build lock of dir (LockDir) for target. While another
// process holds it, the error wraps ErrBuildRunning and names the target and
// the directory. Every sandcast command that writes a build directory locks
// it through this function.
func LockTarget(dir, target string) (func(), error) {
	unlock, err := LockDir(dir)
	if errors.Is(err, ErrBuildRunning) {
		return nil, fmt.Errorf("%w for target %s in %s; wait for it to finish", ErrBuildRunning, target, dir)
	}
	return unlock, err
}

// openNoFollow opens path like os.OpenFile but fails when its last element
// is a symlink, dangling or not (O_NOFOLLOW, on linux and darwin). Only the
// two files sandcast opens in place inside a build directory use it, .lock
// and build.log; every other output goes through fsutil.AtomicWriteFile,
// whose rename replaces a symlink instead of following it.
func openNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	f, err := os.OpenFile(path, flag|syscall.O_NOFOLLOW, perm)
	if err == nil {
		return f, nil
	}
	if fi, lerr := os.Lstat(path); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symlink; sandcast never follows a link there, remove it", path)
	}
	return nil, err
}

func tagOrLatest(t string) string {
	if t == "" {
		return "latest"
	}
	return t
}
