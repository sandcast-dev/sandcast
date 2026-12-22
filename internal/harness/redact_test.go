package harness

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/rhuss/sandcast/internal/manifest"
	"github.com/rhuss/sandcast/internal/redact"
)

// TestRedactServer checks that every field redact.Redactor.Server changes
// reaches the manifest entry.
func TestRedactServer(t *testing.T) {
	s := manifest.MCPServer{
		Name:    "docs",
		Command: []string{"srv", "--api-key", "hunter2"},
		URL:     "https://docs.example.com/mcp?token=hunter3",
		Env:     map[string]string{"API_KEY": "hunter4"},
	}
	reds := RedactServer(redact.NewRedactor(), &s)
	assert.Equal(t, manifest.MCPServer{
		Name:    "docs",
		Command: []string{"srv", "--api-key", "${SANDCAST_SECRET_2}"},
		URL:     "https://docs.example.com/mcp?token=${SANDCAST_SECRET_1}",
		Env:     map[string]string{"API_KEY": "${SANDCAST_SECRET_3}"},
	}, s)
	paths := []string{}
	for _, r := range reds {
		paths = append(paths, r.Path)
	}
	assert.Equal(t, []string{"mcp_servers[docs].url", "mcp_servers[docs].command[2]", "mcp_servers[docs].env.API_KEY"}, paths)
}
