package build

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/rhuss/sandcast/internal/engine"
)

// buildStage builds pass 1. Pass 2 builds FROM its tag; a tag of its own
// keeps a concurrent build of the same image from replacing the stage in
// between.
func (r *run) buildStage(ctx context.Context) error {
	stage, err := stageRef(r.Image)
	if err != nil {
		return err
	}
	r.stage = stage
	r.logRemovedLinks()
	r.Log.Phase(PhasePass1, stage)
	if err := r.Engine.Build(ctx, engine.BuildSpec{
		ContextDir: r.Dir, Containerfile: r.res.Containerfile, Tags: []string{stage},
		Platform: r.Plan.Platform.Value, NoCache: r.NoCacheLayers, Log: r.Log,
	}); err != nil {
		return fmt.Errorf("%w (pass 1): %w; see %s", ErrBuildFailed, err, r.res.BuildLog)
	}
	return nil
}

// keepDebugImage keeps the stage as <image>:sandcast-debug after a step that
// follows pass 1 failed with cause, even when the build was interrupted. It
// returns cause.
func (r *run) keepDebugImage(ctx context.Context, cause error) error {
	cleanup, cancel := cleanupContext(ctx)
	defer cancel()
	debug := r.Image + ":" + DebugTag
	if err := r.Engine.Tag(cleanup, r.stage, debug); err != nil {
		// Report the stage tag that still exists rather than a debug tag
		// that was never created.
		r.res.StageImage = r.stage
		return cause
	}
	_ = r.Engine.RemoveImage(cleanup, r.stage)
	r.res.StageImage = debug
	return cause
}

// cleanupStage removes the stage tag after pass 2, or renames it with
// KeepStage, and removes the debug image of an earlier failed build, which
// is stale now. It does so after an interrupt too, because no later build
// knows the tag of this stage. A failure is only noted in the log.
func (r *run) cleanupStage(ctx context.Context) {
	ctx, cancel := cleanupContext(ctx)
	defer cancel()
	if r.KeepStage {
		r.res.StageImage = r.stage
		kept := r.Image + ":" + StageTag
		if err := r.Engine.Tag(ctx, r.stage, kept); err != nil {
			_, _ = fmt.Fprintf(r.Log, "warning: could not tag %s as %s: %v\n", r.stage, kept, err)
		} else {
			r.res.StageImage = kept
		}
	}
	if r.res.StageImage != r.stage {
		if err := r.Engine.RemoveImage(ctx, r.stage); err != nil {
			_, _ = fmt.Fprintf(r.Log, "warning: could not remove %s: %v\n", r.stage, err)
		}
	}
	debug := r.Image + ":" + DebugTag
	if ok, _ := r.Engine.ImageExists(ctx, debug); ok {
		_ = r.Engine.RemoveImage(ctx, debug)
	}
}

// stageRef returns <image>:sandcast-stage-<random hex>.
func stageRef(image string) (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("stage tag: %w", err)
	}
	return image + ":" + StageTag + "-" + hex.EncodeToString(b[:]), nil
}

// cleanupTimeout bounds image cleanup after a failure or an interrupt.
const cleanupTimeout = 30 * time.Second

// cleanupContext survives the cancellation of ctx, so an interrupted build
// still tags its debug image and removes what it must, but never waits on a
// stuck engine for longer than cleanupTimeout.
func cleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
}
