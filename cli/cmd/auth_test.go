package cmd

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/env"
	"github.com/mozilla-ai/cq/sdk/go/node"

	"github.com/mozilla-ai/cq/cli/internal/auth"
	"github.com/mozilla-ai/cq/cli/internal/credstore"
)

// testAddr is the node the cobra-level tests point at.
const testAddr = "https://platform.example.com"

// stubAuthClient is a cobra-test-local Client implementation: only
// the methods the tests need are stubbed; everything else panics so
// unexpected calls are obvious.
type stubAuthClient struct {
	oauthProviders func(ctx context.Context) ([]auth.Provider, error)
	createAPIKey   func(ctx context.Context, jwt string, req auth.CreateAPIKeyRequest) (auth.CreatedAPIKey, error)
	listAPIKeys    func(ctx context.Context, jwt string) ([]auth.APIKey, error)
	logout         func(ctx context.Context, jwt string, allDevices bool) error
	revokeAPIKey   func(ctx context.Context, jwt string, keyID string) error
}

func (s *stubAuthClient) OAuthProviders(ctx context.Context) ([]auth.Provider, error) {
	if s.oauthProviders == nil {
		panic("OAuthProviders not stubbed")
	}

	return s.oauthProviders(ctx)
}

func (s *stubAuthClient) OAuthNativeStart(context.Context, auth.NativeStartRequest) (string, error) {
	panic("OAuthNativeStart not stubbed")
}

func (s *stubAuthClient) OAuthNativeExchange(context.Context, auth.NativeExchangeRequest) (string, error) {
	panic("OAuthNativeExchange not stubbed")
}

func (s *stubAuthClient) Me(context.Context, string) (auth.User, error) {
	panic("Me not stubbed")
}

func (s *stubAuthClient) ClaimUsername(context.Context, string, string) (auth.User, error) {
	panic("ClaimUsername not stubbed")
}

func (s *stubAuthClient) CreateAPIKey(
	ctx context.Context,
	jwt string,
	req auth.CreateAPIKeyRequest,
) (auth.CreatedAPIKey, error) {
	if s.createAPIKey == nil { // pragma: allowlist secret
		panic("CreateAPIKey not stubbed")
	}

	return s.createAPIKey(ctx, jwt, req)
}

func (s *stubAuthClient) ListAPIKeys(ctx context.Context, jwt string) ([]auth.APIKey, error) {
	if s.listAPIKeys == nil { // pragma: allowlist secret
		panic("ListAPIKeys not stubbed")
	}

	return s.listAPIKeys(ctx, jwt)
}

func (s *stubAuthClient) Logout(ctx context.Context, jwt string, allDevices bool) error {
	if s.logout == nil {
		panic("Logout not stubbed")
	}

	return s.logout(ctx, jwt, allDevices)
}

func (s *stubAuthClient) RevokeAPIKey(ctx context.Context, jwt string, keyID string) error {
	if s.revokeAPIKey == nil { // pragma: allowlist secret
		panic("RevokeAPIKey not stubbed")
	}

	return s.revokeAPIKey(ctx, jwt, keyID)
}

// unreadableStore is a store whose backend never answers.
type unreadableStore struct {
	err error
}

func (s unreadableStore) Delete(node.Addr) (bool, error) {
	return false, s.err
}

func (s unreadableStore) Load() (credstore.Sessions, error) {
	return nil, s.err
}

func (s unreadableStore) Save(node.Addr, credstore.Credentials) error {
	return s.err
}

// newMemStore returns a credential store held in memory,
// which exercises the real keying rather than a hand-rolled double.
func newMemStore() credstore.Store { return credstore.NewInMemoryStore() }

// mustParseAddr returns raw as a node address, failing the test when it is not one.
func mustParseAddr(t *testing.T, raw string) node.Addr {
	t.Helper()

	addr, err := node.ParseAddr(raw)
	require.NoError(t, err)

	return addr
}

// testNode returns the node the cobra-level tests point at.
func testNode(t *testing.T) node.Addr {
	t.Helper()

	return mustParseAddr(t, testAddr)
}

// stubStore returns a WithCredStore option that always yields store.
func stubStore(store credstore.Store) AuthOption {
	return WithCredStore(func() (credstore.Store, error) { return store, nil })
}

// stubClient returns a WithAuthClient option that always yields client,
// ignoring the addr argument.
func stubClient(client auth.Client) AuthOption {
	return WithAuthClient(func(node.Addr, node.ConnectionPolicy) auth.Client { return client })
}

func TestNewAuthCmd_RegistersExpectedSubcommands(t *testing.T) {
	cmd := NewAuthCmd()

	names := make(map[string]bool)
	for _, sub := range cmd.Commands() {
		names[sub.Name()] = true
	}

	require.True(t, names["login"], "expected login subcommand")
	require.True(t, names["logout"], "expected logout subcommand")
	require.True(t, names["providers"], "expected providers subcommand")
	require.True(t, names["status"], "expected status subcommand")
}

func TestAuthLogin_RequiresAddr(t *testing.T) {
	testSetup(t)

	cmd := NewAuthCmd(stubStore(newMemStore()))
	cmd.SetArgs([]string{"login", "github"})

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	err := cmd.ExecuteContext(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), env.Addr)
}

func TestAuthLogout_ClearsStoredCredentials(t *testing.T) {
	testSetup(t)

	store := newMemStore()
	require.NoError(t, store.Save(testNode(t), credstore.Credentials{SessionJWT: "j", Username: "alice"}))

	cmd := NewAuthCmd(stubStore(store))
	cmd.SetArgs([]string{"logout"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	require.NoError(t, cmd.ExecuteContext(context.Background()))
	require.Contains(t, out.String(), "Signed out")

	sessions, err := store.Load()
	require.NoError(t, err)
	require.Zero(t, len(sessions))
}

func TestAuthLogout_AllDevicesRequiresRevoke(t *testing.T) {
	testSetup(t)

	cmd := NewAuthCmd(stubStore(newMemStore()))
	cmd.SetArgs([]string{"logout", "--all-devices"})

	err := cmd.ExecuteContext(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "--all-devices requires --revoke")
}

// Signing out of nothing is what the user asked for,
// so it needs no address and a cleanup script can run it unconditionally.
func TestAuthLogout_NothingStoredNeedsNoAddr(t *testing.T) {
	testSetup(t)

	cmd := NewAuthCmd(stubStore(newMemStore()), stubClient(&stubAuthClient{
		logout: func(context.Context, string, bool) error {
			return nil
		},
	}))
	cmd.SetArgs([]string{"logout", "--revoke"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	require.NoError(t, cmd.ExecuteContext(context.Background()))
	require.Contains(t, out.String(), "already absent")
}

// With one node stored the choice is determined, so no address is needed.
func TestAuthLogout_OneStoredNodeNeedsNoAddr(t *testing.T) {
	testSetup(t)

	store := newMemStore()
	require.NoError(t, store.Save(testNode(t), credstore.Credentials{SessionJWT: "j", Username: "alice"}))

	cmd := NewAuthCmd(stubStore(store))
	cmd.SetArgs([]string{"logout"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	require.NoError(t, cmd.ExecuteContext(context.Background()))
	require.Contains(t, out.String(), "local credentials cleared")
}

// With several nodes stored the choice is not determined, so the candidates are named rather than one being guessed.
func TestAuthLogout_SeveralStoredNodesNameTheCandidates(t *testing.T) {
	testSetup(t)

	store := newMemStore()
	for _, raw := range []string{"https://a.example.com", "https://b.example.com"} {
		require.NoError(t, store.Save(mustParseAddr(t, raw), credstore.Credentials{SessionJWT: "j"}))
	}

	cmd := NewAuthCmd(stubStore(store))
	cmd.SetArgs([]string{"logout"})

	err := cmd.ExecuteContext(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "a.example.com")
	require.Contains(t, err.Error(), "b.example.com")
}

func TestAuthLogout_RevokeAllDevices_RevokesThenClearsStoredCredentials(t *testing.T) {
	testSetup(t)
	setFlag(t, &flagAddr, testAddr)

	store := newMemStore()
	require.NoError(t, store.Save(testNode(t), credstore.Credentials{SessionJWT: "j", Username: "alice"}))

	called := false
	client := &stubAuthClient{
		logout: func(_ context.Context, jwt string, allDevices bool) error {
			called = true
			require.Equal(t, "j", jwt)
			require.True(t, allDevices)

			return nil
		},
	}

	cmd := NewAuthCmd(stubStore(store), stubClient(client))
	cmd.SetArgs([]string{"logout", "--revoke", "--all-devices"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	require.NoError(t, cmd.ExecuteContext(context.Background()))
	require.True(t, called)
	require.Contains(t, out.String(), "all devices")

	sessions, err := store.Load()
	require.NoError(t, err)
	require.Zero(t, len(sessions))
}

func TestAuthStatus_NotSignedInReturnsErrNotFound(t *testing.T) {
	testSetup(t)

	cmd := NewAuthCmd(stubStore(newMemStore()))
	cmd.SetArgs([]string{"status"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	err := cmd.ExecuteContext(context.Background())
	require.ErrorIs(t, err, auth.ErrNotSignedIn)
	require.Contains(t, out.String(), "Not signed in")
}

// A store that cannot be read is not evidence that nothing is stored,
// so the failure is reported rather than rendered as "not signed in".
func TestAuthStatus_StoreFailureIsReported(t *testing.T) {
	testSetup(t)

	want := errors.New("backend boom")

	cmd := NewAuthCmd(stubStore(unreadableStore{err: want}))
	cmd.SetArgs([]string{"status"})

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})

	err := cmd.ExecuteContext(context.Background())
	require.ErrorIs(t, err, want)
	require.NotErrorIs(t, err, auth.ErrNotSignedIn)
	require.NotContains(t, out.String(), "Not signed in")
}

func TestAuthStatus_SignedInRendersIdentity(t *testing.T) {
	testSetup(t)
	setFlag(t, &flagAddr, testAddr)

	store := newMemStore()
	require.NoError(t, store.Save(testNode(t), credstore.Credentials{SessionJWT: "j", Username: "alice"}))

	cmd := NewAuthCmd(stubStore(store))
	cmd.SetArgs([]string{"status"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	require.NoError(t, cmd.ExecuteContext(context.Background()))
	require.Contains(t, out.String(), "https://platform.example.com")
	require.Contains(t, out.String(), "alice")
}

func TestAuthProviders_RequiresAddr(t *testing.T) {
	testSetup(t)

	cmd := NewAuthCmd()
	cmd.SetArgs([]string{"providers"})

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	err := cmd.ExecuteContext(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), env.Addr)
}

func TestAuthProviders_ListsEnabledOnly_AlphabeticallySorted(t *testing.T) {
	testSetup(t)
	setFlag(t, &flagAddr, testAddr)

	client := &stubAuthClient{
		oauthProviders: func(context.Context) ([]auth.Provider, error) {
			return []auth.Provider{
				{Name: "google", DisplayName: "Google", Enabled: true},
				{Name: "azure", DisplayName: "Azure", Enabled: false},
				{Name: "github", DisplayName: "GitHub", Enabled: true},
			}, nil
		},
	}

	cmd := NewAuthCmd(stubClient(client))
	cmd.SetArgs([]string{"providers"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	require.NoError(t, cmd.ExecuteContext(context.Background()))

	// One machine-readable name per line, ready to pipe straight into
	// `cq auth login` or downstream tooling.
	require.Equal(t, "github\ngoogle\n", out.String())
}

func TestAuthProviders_PropagatesPlatformError(t *testing.T) {
	testSetup(t)
	setFlag(t, &flagAddr, testAddr)

	want := errors.New("upstream boom")

	client := &stubAuthClient{
		oauthProviders: func(context.Context) ([]auth.Provider, error) {
			return nil, want
		},
	}

	cmd := NewAuthCmd(stubClient(client))
	cmd.SetArgs([]string{"providers"})

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	err := cmd.ExecuteContext(context.Background())
	require.ErrorIs(t, err, want)
}

func TestAuthLogin_MissingProviderArg_RejectsBeforeRunE(t *testing.T) {
	testSetup(t)
	setFlag(t, &flagAddr, testAddr)

	cmd := NewAuthCmd(stubStore(newMemStore()))
	cmd.SetArgs([]string{"login"})

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	err := cmd.ExecuteContext(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "provider required")
	require.Contains(t, err.Error(), `"cq auth providers"`)
}

func TestAuthLogin_WhitespaceProviderArg_RejectsBeforeRunE(t *testing.T) {
	testSetup(t)
	setFlag(t, &flagAddr, testAddr)

	cmd := NewAuthCmd(stubStore(newMemStore()))
	cmd.SetArgs([]string{"login", "    "})

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	err := cmd.ExecuteContext(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "provider required")
}
