package capture

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHostVersion(t *testing.T) {
	dir := t.TempDir()
	for name, tt := range map[string]struct{ script, want string }{
		"stdout":            {"echo ' tool 1.2.3 '", "tool 1.2.3"},
		"stderr and exit 1": {"echo tool 4.5 >&2; exit 1", "tool 4.5"},
		"several lines":     {"echo first; echo second", "first"},
		"no output, exit 1": {"exit 1", ""},
		"no output, exit 0": {"exit 0", ""},
		"gets the flag":     {"echo \"$1\"", "--version"},
	} {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+tt.script+"\n"), 0o755), name)
		assert.Equal(t, tt.want, hostVersion(context.Background(), path), name)
	}
	assert.Empty(t, hostVersion(context.Background(), filepath.Join(dir, "missing")))
}
