package pipeline

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/engine/enginetest"
	"github.com/rhuss/sandcast/internal/plan"
)

func TestPlatformPrecedence(t *testing.T) {
	asked := 0
	def := func() (Default, error) {
		asked++
		return Default{Value: "linux/amd64", Origin: OriginEngineHost}, nil
	}
	tests := []struct {
		name, flag, manifest string
		want                 plan.Selected
		origin               string
		asked                int
		wantErr              string
	}{
		{name: "flag", flag: "linux/arm64", manifest: "linux/amd64", want: plan.Selected{Value: "linux/arm64", Source: "flag"}},
		{name: "manifest", manifest: "linux/arm64", want: plan.Selected{Value: "linux/arm64", Source: "manifest"}},
		{name: "default", want: plan.Selected{Value: "linux/amd64", Source: "host"}, origin: OriginEngineHost, asked: 1},
		{name: "bad flag", flag: "darwin/arm64", wantErr: `platform "darwin/arm64" (flag) is not supported`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			asked = 0
			got, origin, err := SelectPlatform(tt.flag, tt.manifest, def)
			assert.Equal(t, tt.asked, asked, "the engine is asked only when the default is needed")
			if tt.wantErr != "" {
				require.ErrorAs(t, err, new(*UsageError))
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.origin, origin)
		})
	}
	_, _, err := SelectPlatform("", "", func() (Default, error) {
		return Default{Value: "linux/ppc64le", Origin: OriginEngineHost}, nil
	})
	require.ErrorAs(t, err, new(*UsageError))
	assert.ErrorContains(t, err, `platform "linux/ppc64le" (from the engine host) is not supported: use linux/amd64 or linux/arm64`)
	_, _, err = SelectPlatform("", "", func() (Default, error) { return Default{}, context.Canceled })
	assert.ErrorIs(t, err, context.Canceled)
}

// silentEngine never answers.
type silentEngine struct{ *enginetest.Fake }

func (silentEngine) HostArch(context.Context) (string, error) { select {} }

func TestDefaultPlatform(t *testing.T) {
	ctx := context.Background()
	d, err := DefaultPlatform(ctx, &enginetest.Fake{HostArchitecture: "amd64"}, "linux/arm64")
	require.NoError(t, err)
	assert.Equal(t, Default{Value: "linux/amd64", Origin: OriginEngineHost}, d)

	d, err = DefaultPlatform(ctx, &enginetest.Fake{}, "linux/arm64")
	require.NoError(t, err)
	assert.Equal(t, Default{Value: "linux/arm64", Origin: OriginBinary,
		Message: "the container engine did not report its architecture (fake engine: no host architecture); using linux/arm64 of the sandcast binary"}, d)

	defer func(d time.Duration) { hostArchTimeout = d }(hostArchTimeout)
	assert.Equal(t, 15*time.Second, hostArchTimeout)
	hostArchTimeout = 50 * time.Millisecond
	start := time.Now()
	d, err = DefaultPlatform(ctx, silentEngine{}, "linux/arm64")
	require.NoError(t, err)
	assert.Equal(t, OriginBinary, d.Origin)
	assert.Contains(t, d.Message, "(no answer within 50ms)")
	assert.Less(t, time.Since(start), 5*time.Second, "an engine that ignores the cancellation does not hold sandcast up")

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = DefaultPlatform(cancelled, silentEngine{}, "linux/arm64")
	assert.ErrorIs(t, err, context.Canceled, "an interrupt is no missing answer")

	d = NoEnginePlatform(errors.New("no container engine found"), "linux/amd64")
	assert.Equal(t, OriginBinary, d.Origin)
	assert.Contains(t, d.Message, "(no container engine found); using linux/amd64 of the sandcast binary")
}

// The notice about emulation waits for the engine only when it was not asked
// before, and not for long.
func TestRuntimeNoticesDoNotWaitForever(t *testing.T) {
	defer func(d time.Duration) { hostArchTimeout = d }(hostArchTimeout)
	hostArchTimeout = 50 * time.Millisecond
	planned := &Planned{Plan: &plan.Plan{Platform: plan.Selected{Value: "linux/amd64"}}, EmulationUnsafe: []string{"rust"}}
	start := time.Now()
	assert.Empty(t, RuntimeNotices(context.Background(), Env{Engine: silentEngine{}}, planned))
	assert.Less(t, time.Since(start), 5*time.Second)
	eng := &enginetest.Fake{HostArchitecture: "arm64"}
	assert.Len(t, RuntimeNotices(context.Background(), Env{Engine: eng}, planned), 1)
	for _, origin := range []string{OriginEngineHost, OriginBinary} {
		planned.PlatformOrigin = origin
		assert.Empty(t, RuntimeNotices(context.Background(), Env{Engine: eng}, planned))
	}
	assert.Equal(t, 1, eng.CountOp("hostarch"), "a default platform needs no second question")
}
