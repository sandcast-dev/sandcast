package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPhasesBeforeTheLockAreAnnounced checks that the phases that run before
// build.log starts are announced on stderr, in order, and that stdout stays
// free of them (spec 004 FR-003).
func TestPhasesBeforeTheLockAreAnnounced(t *testing.T) {
	ta := newTestApp(t)
	ta.project(t)
	require.Equal(t, 0, ta.run("build", "--json"), ta.stderr.String())
	stderr := ta.stderr.String()
	planning := strings.Index(stderr, "planning demo for the openshell target\n")
	probing := strings.Index(stderr, "probing "+communityBase+" for linux/arm64 (pulling the image if needed)\n")
	building := strings.Index(stderr, "building localhost/demo:latest (log: .sandcast/build/openshell/build.log)\n")
	assert.True(t, planning == 0 && planning < probing && probing < building, stderr)
	assert.True(t, json.Valid(ta.stdout.Bytes()), "stdout is one JSON document")

	require.Equal(t, 0, ta.run("plan"))
	assert.True(t, strings.HasPrefix(ta.stderr.String(), "planning demo for the openshell target\n"), ta.stderr.String())
	assert.NotContains(t, ta.stdout.String(), "planning")
	assert.Equal(t, ExitUsage, ta.run("plan", "--target", "nope"))
	assert.NotContains(t, ta.stderr.String(), "planning", "nothing is planned for an unknown target")

	require.Equal(t, 0, ta.run("probe"))
	assert.NotContains(t, ta.stderr.String(), "planning", "probe plans nothing")
}
