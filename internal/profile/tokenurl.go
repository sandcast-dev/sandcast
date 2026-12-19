package profile

import (
	"errors"
	"net/url"
	"strings"
)

// Token endpoint rules mirrored from crates/openshell-core/src/token_endpoint.rs
// at the pinned OpenShell release. Messages match upstream.

const githubAppInstallationPlaceholder = "{installation_id}"

var (
	errNotAbsoluteURL = errors.New("must be an absolute URL")
	errCaretInPath    = errors.New(
		"contains a literal caret (^) in its path. Confirm the intended destination and reconfigure the URL")
	errGithubAppTemplate = errors.New(
		"must end with /app/installations/{installation_id}/access_tokens and contain one installation ID placeholder")
	errNoHost       = errors.New("must include a host")
	errScheme       = errors.New("must use https, or http for a loopback host")
	errUserInfo     = errors.New("must not include user information")
	errQueryOrFragm = errors.New("must not include a query or fragment")
)

// parseAuthURL mirrors parse_auth_url: an absolute URL whose effective path
// does not change when its carets are replaced. A caret in the query, the
// password or a removed dot segment does not change the destination.
func parseAuthURL(raw string) (*url.URL, error) {
	u, err := parseAbsoluteURL(raw)
	if err != nil {
		return nil, err
	}
	if strings.Contains(raw, "^") {
		replaced, err := parseAbsoluteURL(strings.ReplaceAll(raw, "^", "_"))
		if err != nil {
			return nil, err
		}
		if effectivePath(replaced) != effectivePath(u) {
			return nil, errCaretInPath
		}
	}
	return u, nil
}

// validateGithubAppTemplate mirrors validate_github_app_template.
func validateGithubAppTemplate(template string) error {
	if !strings.HasSuffix(template, "/app/installations/"+githubAppInstallationPlaceholder+"/access_tokens") ||
		strings.Count(template, githubAppInstallationPlaceholder) != 1 {
		return errGithubAppTemplate
	}
	endpoint := strings.ReplaceAll(template, githubAppInstallationPlaceholder, "1")
	u, err := parseAbsoluteURL(strings.TrimSpace(endpoint))
	if err != nil {
		return err
	}
	return validateTokenEndpoint(u)
}

// validateTokenEndpoint mirrors validate_token_endpoint.
func validateTokenEndpoint(u *url.URL) error {
	host := u.Hostname()
	if host == "" {
		return errNoHost
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
	case "http":
		if !isTokenEndpointLoopbackHost(host) {
			return errScheme
		}
	default:
		return errScheme
	}
	if u.User != nil {
		return errUserInfo
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errQueryOrFragm
	}
	return nil
}

// isTokenEndpointLoopbackHost mirrors is_loopback_host in token_endpoint.rs.
func isTokenEndpointLoopbackHost(host string) bool {
	switch host {
	case "localhost", "127.0.0.1", "::1", "[::1]":
		return true
	}
	return false
}

func parseAbsoluteURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return nil, errNotAbsoluteURL
	}
	return u, nil
}

// effectivePath is the path after dot-segment removal, as the URL parser
// upstream reports it.
func effectivePath(u *url.URL) string {
	return u.ResolveReference(&url.URL{Path: u.EscapedPath()}).EscapedPath()
}
