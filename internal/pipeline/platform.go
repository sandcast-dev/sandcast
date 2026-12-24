package pipeline

import (
	"context"
	"fmt"
	"time"

	"github.com/rhuss/sandcast/internal/engine"
	"github.com/rhuss/sandcast/internal/mise"
	"github.com/rhuss/sandcast/internal/plan"
)

// Origins of the default platform. They appear in messages only: the plan
// records the source "host" for both, so it does not tell which machine
// answered.
const (
	OriginEngineHost = "engine host"
	OriginBinary     = "sandcast binary"
)

// hostArchTimeout bounds the question for the engine host's architecture;
// tests shorten it.
var hostArchTimeout = 15 * time.Second

// Default is the platform used without a platform flag and a manifest
// platform.
type Default struct {
	// Value is linux/<architecture>.
	Value string
	// Origin is OriginEngineHost or OriginBinary.
	Origin string
	// Message says why the engine host did not decide, "" when it did.
	Message string
}

// DefaultPlatform returns the platform of the machine the engine runs
// containers on, so images are built natively, also on a remote connection
// (spec 004 FR-015). When the engine does not answer within hostArchTimeout,
// it is fallback, the platform of the sandcast binary (FR-016). The only
// error is that of a cancelled ctx.
func DefaultPlatform(ctx context.Context, eng engine.Engine, fallback string) (Default, error) {
	arch, err := hostArch(ctx, eng)
	if ctx.Err() != nil {
		return Default{}, ctx.Err()
	}
	if err != nil {
		return NoEnginePlatform(err, fallback), nil
	}
	return Default{Value: "linux/" + arch, Origin: OriginEngineHost}, nil
}

// hostArch asks the engine for the architecture of its host and waits for
// at most hostArchTimeout, also when the engine ignores the cancellation.
func hostArch(ctx context.Context, eng engine.Engine) (string, error) {
	type answer struct {
		arch string
		err  error
	}
	askCtx, cancel := context.WithTimeout(ctx, hostArchTimeout)
	defer cancel()
	ch := make(chan answer, 1)
	// A stopped client may take its grace period to end; nobody waits for it.
	go func() {
		arch, err := eng.HostArch(askCtx)
		ch <- answer{arch, err}
	}()
	select {
	case a := <-ch:
		return a.arch, a.err
	case <-askCtx.Done():
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return "", fmt.Errorf("no answer within %s", hostArchTimeout)
	}
}

// NoEnginePlatform is the default without an answer of the engine for the
// given reason: the platform of the sandcast binary.
func NoEnginePlatform(reason error, fallback string) Default {
	return Default{
		Value: fallback, Origin: OriginBinary,
		Message: fmt.Sprintf("the container engine did not report its architecture (%v); using %s of the sandcast binary", reason, fallback),
	}
}

// SelectPlatform applies the precedence flag, manifest, default (FR-026a of
// spec 001, FR-015 of spec 004). def is called only when flag and manifest
// are empty. The second result is the origin of the default, "" otherwise.
func SelectPlatform(flag, manifestValue string, def func() (Default, error)) (plan.Selected, string, error) {
	var sel plan.Selected
	var origin string
	switch {
	case flag != "":
		sel = plan.Selected{Value: flag, Source: "flag"}
	case manifestValue != "":
		sel = plan.Selected{Value: manifestValue, Source: "manifest"}
	default:
		d, err := def()
		if err != nil {
			return sel, "", err
		}
		sel, origin = plan.Selected{Value: d.Value, Source: "host"}, d.Origin
	}
	if _, err := mise.Platform(sel.Value); err != nil {
		source := sel.Source
		if origin != "" {
			source = "from the " + origin
		}
		return sel, origin, usage("platform %q (%s) is not supported: use linux/amd64 or linux/arm64", sel.Value, source)
	}
	return sel, origin, nil
}
