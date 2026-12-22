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

// lintCredential lints a profile with one credential that has the given extra
// YAML lines, each indented for the credential mapping.
func lintCredential(t *testing.T, lines ...string) []string {
	t.Helper()
	doc := "id: example\ndisplay_name: Example\ncredentials:\n  - name: token\n    env_vars: [EXAMPLE_TOKEN]\n"
	for _, l := range lines {
		doc += "    " + l + "\n"
	}
	p, err := Parse([]byte(doc), "example.yaml")
	require.NoError(t, err)
	msgs := []string{}
	for _, d := range Lint(p, "example.yaml") {
		msgs = append(msgs, d.Message)
	}
	return msgs
}

func TestGithubAppInstallationStrategyIsSupported(t *testing.T) {
	assert.Empty(t, lintCredential(t, "auth_style: bearer", "header_name: authorization", "refresh:",
		"  strategy: github_app_installation",
		"  token_url: https://api.github.com/app/installations/{installation_id}/access_tokens"))
}

func TestPathSubtreeAuthStyleIsSupported(t *testing.T) {
	assert.Empty(t, lintCredential(t, "auth_style: path_subtree", "path_template: /bot{credential}/"))
}

func TestStablePlaceholderAcceptedWithoutGatewayRefresh(t *testing.T) {
	assert.Empty(t, lintCredential(t, "stable_placeholder: true"))
	for _, strategy := range []string{"static", "external"} {
		assert.Empty(t, lintCredential(t, "stable_placeholder: true", "refresh:", "  strategy: "+strategy), strategy)
	}
}

func TestStablePlaceholderRejectedWithGatewayMintedCredentials(t *testing.T) {
	for _, strategy := range []string{
		"oauth2_refresh_token",
		"oauth2_client_credentials",
		"google_service_account_jwt",
		"aws_sts_assume_role",
		"github_app_installation",
	} {
		msgs := lintCredential(t, "stable_placeholder: true", "refresh:", "  strategy: "+strategy,
			"  token_url: https://auth.example.com/app/installations/{installation_id}/access_tokens")
		assert.Equal(t, []string{"stable_placeholder is incompatible with gateway-managed credential refresh"}, msgs, strategy)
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

// The first six URLs are the vectors of the upstream test
// checks_the_effective_path_before_losing_the_caret_spelling.
func TestParseAuthURL(t *testing.T) {
	for raw, want := range map[string]error{
		"https://example.com/a^b":                errCaretInPath,
		"https://example.com/a^%5E":              errCaretInPath,
		`https:\example.com\a^b`:                 errCaretInPath,
		"https://example.com/%5E/%5e/%255E":      nil,
		"https://example.com/a^b/../token":       nil,
		"https://user:p^w@example.com/%5E?x=^#^": nil,
		"https:example.com/a^b":                  errCaretInPath,
		"https://example.com/a^b/%2e%2E/token":   nil,
		"https://auth.example.com/token?x=a^b":   nil,
		"https://auth.example.com:65535/token":   nil,
		"https://auth.example.com:65536/token":   errNotAbsoluteURL,
		"https://":                               errNotAbsoluteURL,
		"/oauth/token":                           errNotAbsoluteURL,
		"":                                       errNotAbsoluteURL,
	} {
		_, err := parseAuthURL(raw)
		if want == nil {
			assert.NoError(t, err, raw)
		} else {
			assert.ErrorIs(t, err, want, raw)
		}
	}
}

// The upstream parser strips surrounding whitespace.
func TestParseAuthURLTrimsWhitespace(t *testing.T) {
	u, err := parseAuthURL(" https://auth.example.com/token\n")
	require.NoError(t, err)
	assert.Equal(t, "https://auth.example.com/token", u.String())
}

func TestValidateGithubAppTemplate(t *testing.T) {
	const suffix = "/app/installations/{installation_id}/access_tokens"
	for template, want := range map[string]error{
		"https://api.github.com" + suffix:                nil,
		"https://ghe.example.com/api/v3" + suffix:        nil,
		"HTTPS://GHE.example.com" + suffix:               nil,
		"http://localhost:8080" + suffix:                 nil,
		"http://LOCALHOST:8080" + suffix:                 nil,
		"http://127.0.0.1:9000" + suffix:                 nil,
		"http://[::1]:9000" + suffix:                     nil,
		"http://ghe.example.com" + suffix:                errScheme,
		"http://localhost.example.com" + suffix:          errScheme,
		"ftp://ghe.example.com" + suffix:                 errScheme,
		"https://user:pass@ghe.example.com" + suffix:     errUserInfo,
		"https://ghe.example.com/?next=" + suffix:        errQueryOrFragm,
		"https://ghe.example.com/#" + suffix:             errQueryOrFragm,
		"foo:" + suffix:                                  errNoHost,
		suffix:                                           errNotAbsoluteURL,
		"https://ghe.example.com:99999" + suffix:         errNotAbsoluteURL,
		"https://{installation_id}.example.com" + suffix: errGithubAppTemplate,
		"https://ghe.example.com" + suffix + "/":         errGithubAppTemplate,
	} {
		err := validateGithubAppTemplate(template)
		if want == nil {
			assert.NoError(t, err, template)
		} else {
			assert.ErrorIs(t, err, want, template)
		}
	}
}

// v0.1.13 parses allowed_ips with parse_ip_net, which trims whitespace.
func TestAllowedIPsEntryWithWhitespaceIsValid(t *testing.T) {
	p, err := Parse([]byte("id: example\ndisplay_name: Example\nendpoints:\n  - host: api.example.com\n    port: 443\n    allowed_ips: [\" 10.0.0.0/8 \"]\n"), "ws.yaml")
	require.NoError(t, err)
	assert.Empty(t, Lint(p, "ws.yaml"))
}

func TestAllowedIPsBlockedEntryWithWhitespaceIsRejected(t *testing.T) {
	p, err := Parse([]byte("id: example\ndisplay_name: Example\nendpoints:\n  - host: api.example.com\n    port: 443\n    allowed_ips: [\" 169.254.0.0/16\"]\n"), "ws.yaml")
	require.NoError(t, err)
	msgs := []string{}
	for _, d := range Lint(p, "ws.yaml") {
		msgs = append(msgs, d.Message)
	}
	require.Len(t, msgs, 1)
	assert.Contains(t, msgs[0], "always-blocked allowed_ips entry")
}

func TestNullBooleansAreRejected(t *testing.T) {
	const head = "id: example\ndisplay_name: Example\n"
	const endpoint = head + "endpoints:\n  - host: api.example.com\n    port: 443\n    "
	for doc, path := range map[string]string{
		head + "inference_capable: null\n":                   "inference_capable",
		endpoint + "allow_encoded_slash: null\n":             "endpoints[0].allow_encoded_slash",
		endpoint + "websocket_credential_rewrite: null\n":    "endpoints[0].websocket_credential_rewrite",
		endpoint + "request_body_credential_rewrite: null\n": "endpoints[0].request_body_credential_rewrite",
		endpoint + "allow_uninspected_credentials: ~\n":      "endpoints[0].allow_uninspected_credentials",
	} {
		_, err := Parse([]byte(doc), "example.yaml")
		assert.ErrorContains(t, err, path+": null is not a boolean")
	}
}
