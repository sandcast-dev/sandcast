package profile

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Schema additions between OpenShell v0.1.3 and v0.1.13
// (crates/openshell-providers/src/profiles.rs).

func TestStablePlaceholderDefaultsFalse(t *testing.T) {
	p, err := Parse([]byte("id: plain\ndisplay_name: Plain\ncredentials:\n  - name: token\n    env_vars: [TOKEN]\n"), "plain.yaml")
	require.NoError(t, err)
	assert.False(t, p.Credentials[0].StablePlaceholder)

	out, err := Marshal(p)
	require.NoError(t, err)
	assert.NotContains(t, string(out), "stable_placeholder")
}

func TestStablePlaceholderRoundTrips(t *testing.T) {
	p, err := Parse([]byte("id: stable\ndisplay_name: Stable\ncredentials:\n  - name: token\n    env_vars: [TOKEN]\n    stable_placeholder: true\n"), "stable.yaml")
	require.NoError(t, err)
	assert.True(t, p.Credentials[0].StablePlaceholder)

	out, err := Marshal(p)
	require.NoError(t, err)
	assert.Contains(t, string(out), "stable_placeholder: true")
}

func TestGithubAppInstallationStrategyIsSupported(t *testing.T) {
	p, err := Parse([]byte("id: gh-app\ndisplay_name: GH App\ncredentials:\n  - name: token\n    env_vars: [GITHUB_TOKEN]\n    auth_style: bearer\n    header_name: authorization\n    refresh:\n      strategy: github_app_installation\n      token_url: https://api.github.com/app/installations/{installation_id}/access_tokens\n"), "gh-app.yaml")
	require.NoError(t, err)
	for _, d := range Lint(p, "gh-app.yaml") {
		assert.NotEqual(t, "credentials.refresh.strategy", d.Field, d.Message)
	}
}

func TestPathSubtreeAuthStyleIsSupported(t *testing.T) {
	p, err := Parse([]byte("id: subtree\ndisplay_name: Subtree\ncredentials:\n  - name: token\n    env_vars: [TOKEN]\n    auth_style: path_subtree\n    path_template: /bot{credential}/\n"), "subtree.yaml")
	require.NoError(t, err)
	for _, d := range Lint(p, "subtree.yaml") {
		assert.NotEqual(t, "credentials.auth_style", d.Field, d.Message)
	}
}

func TestPathSubtreeRequiresPathTemplate(t *testing.T) {
	p, err := Parse([]byte("id: subtree\ndisplay_name: Subtree\ncredentials:\n  - name: token\n    env_vars: [TOKEN]\n    auth_style: path_subtree\n"), "subtree.yaml")
	require.NoError(t, err)
	msgs := []string{}
	for _, d := range Lint(p, "subtree.yaml") {
		msgs = append(msgs, d.Message)
	}
	assert.Contains(t, msgs, "path_template is required for path_subtree auth")
}

func TestParseAuthURLAllowsCaretOutsideEffectivePath(t *testing.T) {
	for _, raw := range []string{
		"https://auth.example.com/oauth/token?x=a^b",
		"https://auth.example.com/a/^/../token",
	} {
		_, err := parseAuthURL(raw)
		assert.NoError(t, err, raw)
	}
	_, err := parseAuthURL("https://auth.example.com/a^b/token")
	assert.Error(t, err)
}
