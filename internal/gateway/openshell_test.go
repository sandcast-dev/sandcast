package gateway

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeRunner struct {
	calls   [][]string
	answers map[string]string // first two args joined -> stdout
	err     error
}

func (f *fakeRunner) Run(_ context.Context, bin string, args []string) ([]byte, []byte, error) {
	f.calls = append(f.calls, append([]string{bin}, args...))
	if f.err != nil {
		return nil, []byte("boom"), f.err
	}
	key := strings.Join(args, " ")
	for prefix, out := range f.answers {
		if strings.Contains(key, prefix) {
			return []byte(out), nil, nil
		}
	}
	return nil, nil, nil
}

func TestCheckVersion(t *testing.T) {
	ctx := context.Background()

	// Every release on the pinned minor line is accepted: the exact pin, an
	// older patch, a newer patch, and a pre-release or build suffix. Only an
	// older patch comes with a warning.
	for v, older := range map[string]bool{
		"0.1.13": false, "v0.1.13": false, "0.1.13-dev.4": false, "0.1.14": false, "0.1.100": false,
		"0.1.3": true, "0.1.2": true, "0.1.9": true, "0.1.3-dev.102": true, "v0.1.3": true,
	} {
		c := &Client{Runner: &fakeRunner{answers: map[string]string{"--version": "openshell " + v + "\n"}}}
		warning, err := c.CheckVersion(ctx)
		require.NoErrorf(t, err, "version %s should be accepted", v)
		if older {
			assert.Contains(t, warning, "is older than the pinned v0.1.13", v)
		} else {
			assert.Empty(t, warning, v)
		}
	}

	// A different minor or major line is rejected.
	for _, v := range []string{"0.2.0", "0.0.9", "1.0.0"} {
		c := &Client{Runner: &fakeRunner{answers: map[string]string{"--version": "openshell " + v + "\n"}}}
		_, err := c.CheckVersion(ctx)
		require.ErrorIsf(t, err, ErrVersion, "version %s should be rejected", v)
		assert.Contains(t, err.Error(), "requires an openshell 0.1.x release")
		assert.Contains(t, err.Error(), "pinned to v0.1.13")
	}

	missing := &Client{Runner: &fakeRunner{err: &exec.Error{Name: "openshell", Err: exec.ErrNotFound}}}
	_, err := missing.CheckVersion(ctx)
	require.ErrorIs(t, err, ErrMissing)
	assert.Contains(t, err.Error(), "v0.1.13")
}

func TestListProfiles(t *testing.T) {
	r := &fakeRunner{answers: map[string]string{
		"profile list": `[{"id":"pypi","resource_version":1,"scope":"workspace","source":"custom"},{"id":"github","resource_version":3,"scope":"workspace","source":"custom"}]`,
	}}
	c := &Client{Runner: r, Extra: []string{"--gateway", "test"}}
	got, err := c.ListProfiles(context.Background(), ScopeWorkspace, "team")
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "github", got[0].ID)
	assert.Equal(t, 3, got[0].ResourceVersion)
	assert.Equal(t, []string{"openshell", "--gateway", "test", "profile", "list", "-o", "json", "--workspace", "team"}, r.calls[0])
}

func TestImportExportUpdateArgs(t *testing.T) {
	r := &fakeRunner{}
	c := &Client{Runner: r}
	ctx := context.Background()
	require.NoError(t, c.Import(ctx, "/b/profiles", ScopePlatform, "ignored"))
	require.NoError(t, c.ImportFile(ctx, "/b/profiles/x.yaml", ScopeWorkspace, ""))
	_, err := c.Export(ctx, "github", ScopeWorkspace, "")
	require.NoError(t, err)
	require.NoError(t, c.Update(ctx, "github", "/b/profiles/github.yaml", ScopePlatform, ""))
	assert.Equal(t, [][]string{
		{"openshell", "profile", "import", "--from", "/b/profiles", "--global"},
		{"openshell", "profile", "import", "--file", "/b/profiles/x.yaml"},
		{"openshell", "profile", "export", "github", "-o", "yaml"},
		{"openshell", "profile", "update", "github", "--file", "/b/profiles/github.yaml", "--global"},
	}, r.calls)
}

func TestRunErrorIncludesStderr(t *testing.T) {
	c := &Client{Runner: &fakeRunner{err: errors.New("exit status 1")}}
	err := c.Import(context.Background(), "/x", ScopeWorkspace, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "boom")
}

func TestActiveGateway(t *testing.T) {
	ctx := context.Background()
	t.Setenv("OPENSHELL_GATEWAY", "")
	t.Setenv("OPENSHELL_GATEWAY_ENDPOINT", "")
	list := `[
  {"active": false, "name": "local", "type": "local", "is_remote": false, "endpoint": "http://127.0.0.1:8080"},
  {"active": true, "name": "cluster", "type": "remote", "is_remote": true, "endpoint": "https://gw.example.com"}
]`
	r := &fakeRunner{answers: map[string]string{"gateway list -o json": list}}
	c := &Client{Runner: r, Extra: []string{"--gateway", "cluster"}}
	g, err := c.ActiveGateway(ctx)
	require.NoError(t, err)
	require.NotNil(t, g)
	assert.Equal(t, "cluster", g.Name)
	assert.True(t, g.Remote())
	assert.Equal(t, []string{"openshell", "--gateway", "cluster", "gateway", "list", "-o", "json"}, r.calls[0])

	// The gateway the client selects decides, not the active flag.
	selected := `[{"active": true, "name": "local", "type": "local"}, {"active": false, "name": "prod", "type": "remote", "is_remote": true}]`
	g, err = (&Client{Runner: &fakeRunner{answers: map[string]string{"gateway list": selected}}, Extra: []string{"--gateway", "prod"}}).ActiveGateway(ctx)
	require.NoError(t, err)
	assert.Equal(t, "prod", g.Name, "--gateway selects the gateway")
	t.Setenv("OPENSHELL_GATEWAY", "prod")
	g, err = (&Client{Runner: &fakeRunner{answers: map[string]string{"gateway list": selected}}}).ActiveGateway(ctx)
	require.NoError(t, err)
	assert.Equal(t, "prod", g.Name, "OPENSHELL_GATEWAY selects the gateway")
	t.Setenv("OPENSHELL_GATEWAY", "")
	t.Setenv("OPENSHELL_GATEWAY_ENDPOINT", "")
	g, err = (&Client{Runner: &fakeRunner{answers: map[string]string{"gateway list": selected}}, Extra: []string{"--gateway", "missing"}}).ActiveGateway(ctx)
	require.NoError(t, err)
	assert.Nil(t, g, "a selected gateway that is not listed is unknown, not the active one")
	t.Setenv("OPENSHELL_GATEWAY_ENDPOINT", "https://prod.example.com")
	withEndpoint := `[{"active": true, "name": "local", "type": "local"}, {"active": false, "name": "prod", "type": "remote", "is_remote": true, "endpoint": "https://prod.example.com"}]`
	g, err = (&Client{Runner: &fakeRunner{answers: map[string]string{"gateway list": withEndpoint}}}).ActiveGateway(ctx)
	require.NoError(t, err)
	assert.Equal(t, "prod", g.Name, "OPENSHELL_GATEWAY_ENDPOINT selects the gateway")
	t.Setenv("OPENSHELL_GATEWAY_ENDPOINT", "")

	local := &Client{Runner: &fakeRunner{answers: map[string]string{"gateway list": `[{"active": true, "name": "local", "type": "local", "is_remote": false}]`}}}
	g, err = local.ActiveGateway(ctx)
	require.NoError(t, err)
	assert.False(t, g.Remote())

	none := &Client{Runner: &fakeRunner{answers: map[string]string{"gateway list": `[{"active": false, "name": "x"}]`}}}
	g, err = none.ActiveGateway(ctx)
	require.NoError(t, err)
	assert.Nil(t, g)
	assert.False(t, g.Remote(), "a nil entry is not remote")

	_, err = (&Client{Runner: &fakeRunner{answers: map[string]string{"gateway list": `{not json`}}}).ActiveGateway(ctx)
	assert.Error(t, err)
	_, err = (&Client{Runner: &fakeRunner{err: errors.New("exit status 1")}}).ActiveGateway(ctx)
	assert.Error(t, err)
	_, err = (&Client{Runner: &fakeRunner{err: &exec.Error{Name: "openshell", Err: exec.ErrNotFound}}}).ActiveGateway(ctx)
	assert.ErrorIs(t, err, ErrMissing)
}
