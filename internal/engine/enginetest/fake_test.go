package enginetest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/engine"
)

// blockingEngine runs until its context ends, like a container whose check
// hangs.
type blockingEngine struct{ *Fake }

func (e *blockingEngine) Run(ctx context.Context, spec engine.RunSpec) ([]byte, []byte, error) {
	<-ctx.Done()
	return []byte("partial\n"), nil, fmt.Errorf("signal: terminated")
}

func TestRunWithinStopsAHangingContainer(t *testing.T) {
	eng := &blockingEngine{Fake: &Fake{}}
	stdout, _, err := engine.RunWithin(context.Background(), eng, engine.RunSpec{Image: "img"}, 20*time.Millisecond)
	require.ErrorIs(t, err, engine.ErrRunTimeout)
	assert.Contains(t, err.Error(), "20ms")
	assert.Equal(t, "partial\n", string(stdout), "the output up to the deadline is kept")

	// A cancelled parent is an interrupt, not a timeout.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = engine.RunWithin(ctx, eng, engine.RunSpec{Image: "img"}, time.Hour)
	require.Error(t, err)
	assert.NotErrorIs(t, err, engine.ErrRunTimeout)

	// A run that finishes in time is passed through.
	f := &Fake{RunFunc: func(engine.RunSpec) ([]byte, []byte, error) { return []byte("ok"), nil, nil }}
	stdout, _, err = engine.RunWithin(context.Background(), f, engine.RunSpec{Image: "img"}, time.Hour)
	require.NoError(t, err)
	assert.Equal(t, "ok", string(stdout))
}

func TestFakeRecordsCalls(t *testing.T) {
	f := &Fake{Digests: map[string]string{"img": "sha256:x"}}
	ctx := context.Background()
	require.NoError(t, f.Pull(ctx, "img", "linux/arm64"))
	d, err := f.Digest(ctx, "img")
	require.NoError(t, err)
	assert.Equal(t, "sha256:x", d)
	_, err = f.Digest(ctx, "other")
	assert.ErrorIs(t, err, engine.ErrNoDigest)
	require.NoError(t, f.Build(ctx, engine.BuildSpec{Tags: []string{"out:1"}, Labels: map[string]string{"k": "v"}}))
	ok, err := f.ImageExists(ctx, "out:1")
	require.NoError(t, err)
	assert.True(t, ok)
	labels, err := f.Labels(ctx, "out:1")
	require.NoError(t, err)
	assert.Equal(t, "v", labels["k"])
	assert.Equal(t, 1, f.CountOp("pull"))
	assert.Equal(t, 1, f.CountOp("build"))
}

func TestFakePush(t *testing.T) {
	f := &Fake{PushDigests: map[string]string{"a": "sha256:x"}, PushErr: map[string]error{"b": errors.New("denied")}}
	var log strings.Builder
	d, err := f.Push(context.Background(), "a", &log)
	require.NoError(t, err)
	assert.Equal(t, "sha256:x", d)
	assert.Contains(t, log.String(), "Pushing a")
	_, err = f.Push(context.Background(), "b", nil)
	assert.EqualError(t, err, "denied")
}

func TestFakeHostArch(t *testing.T) {
	_, err := (&Fake{}).HostArch(context.Background())
	assert.Error(t, err, "a fake without an architecture fails like an engine that cannot report it")
	got, err := (&Fake{HostArchitecture: "amd64"}).HostArch(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "amd64", got)
}
