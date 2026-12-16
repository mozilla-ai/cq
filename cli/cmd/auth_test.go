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

// unreadableStore is a store that reports err rather than answering.
type unreadableStore struct {
	// err is the failure reported by every call.
	err error

	// clears makes DeleteAll succeed instead, which models a store that is cleared without being read.
	clears bool
}

func (s unreadableStore) Delete(node.Addr) (bool, error) {
	return false, s.err
}

func (s unreadableStore) DeleteAll() error {
	if s.clears {
		return nil
	}

	return s.err
}

func (s unreadableStore) Load() (*credstore.NodeCredentials, error) {
	return nil, s.err
}

func (s unreadableStore) Save(credstore.NodeCredential) error {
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
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       testNode(t),
		Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
	}))

	cmd := NewAuthCmd(stubStore(store))
	cmd.SetArgs([]string{"logout"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	require.NoError(t, cmd.ExecuteContext(context.Background()))
	require.Contains(t, out.String(), "Signed out")

	creds, err := store.Load()
	require.NoError(t, err)
	require.Empty(t, creds.All())
}

func TestAuthLogout_AllDevicesRequiresRevoke(t *testing.T) {
	testSetup(t)

	cmd := NewAuthCmd(stubStore(newMemStore()))
	cmd.SetArgs([]string{"logout", "--all-devices"})

	err := cmd.ExecuteContext(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "--all-devices requires --revoke")
}

// Reporting a sign-out that never happened would be a lie,
// so signing out of nothing names the state rather than announcing success.
func TestAuthLogout_NothingStoredIsReported(t *testing.T) {
	testSetup(t)

	cmd := NewAuthCmd(stubStore(newMemStore()), stubClient(&stubAuthClient{
		logout: func(context.Context, string, bool) error {
			return nil
		},
	}))
	cmd.SetArgs([]string{"logout", "--revoke"})

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})

	err := cmd.ExecuteContext(context.Background())
	require.ErrorIs(t, err, errNotSignedIn)
	require.NotContains(t, out.String(), "Signed out")
}

// Credentials this release cannot read are still stored,
// so signing out must name the remedy rather than report that there was nothing to do.
func TestAuthLogout_CredentialsItCannotRead_NameTheRemedy(t *testing.T) {
	testSetup(t)

	cmd := NewAuthCmd(stubStore(unreadableStore{err: credstore.ErrUnreadable}))
	cmd.SetArgs([]string{"logout"})

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})

	err := cmd.ExecuteContext(context.Background())
	require.ErrorIs(t, err, errCredentialsUnreadable)
	require.NotContains(t, out.String(), "already absent")
}

// With one node stored the choice is determined, so no address is needed.
func TestAuthLogout_OneStoredNodeNeedsNoAddr(t *testing.T) {
	testSetup(t)

	store := newMemStore()
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       testNode(t),
		Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
	}))

	cmd := NewAuthCmd(stubStore(store))
	cmd.SetArgs([]string{"logout"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	require.NoError(t, cmd.ExecuteContext(context.Background()))
	require.Contains(t, out.String(), "removed local credentials: true")
}

// With several nodes stored the choice is not determined, so the candidates are named rather than one being guessed.
func TestAuthLogout_SeveralStoredNodesNameTheCandidates(t *testing.T) {
	testSetup(t)

	store := newMemStore()
	for _, raw := range []string{"https://a.example.com", "https://b.example.com"} {
		require.NoError(t, store.Save(credstore.NodeCredential{
			Addr:       mustParseAddr(t, raw),
			Credential: credstore.Credential{SessionJWT: "j"},
		}))
	}

	cmd := NewAuthCmd(stubStore(store))
	cmd.SetArgs([]string{"logout"})

	err := cmd.ExecuteContext(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "a.example.com")
	require.Contains(t, err.Error(), "b.example.com")
}

// --revoke on its own invalidates the session for this device,
// so it must not widen the revocation to every device the user is signed in on.
func TestAuthLogout_Revoke_RevokesThisDeviceOnly(t *testing.T) {
	testSetup(t)
	setFlag(t, &flagAddr, testAddr)

	store := newMemStore()
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       testNode(t),
		Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
	}))

	called := false
	client := &stubAuthClient{
		logout: func(_ context.Context, jwt string, allDevices bool) error {
			called = true
			require.Equal(t, "j", jwt)
			require.False(t, allDevices)

			return nil
		},
	}

	cmd := NewAuthCmd(stubStore(store), stubClient(client))
	cmd.SetArgs([]string{"logout", "--revoke"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	require.NoError(t, cmd.ExecuteContext(context.Background()))
	require.True(t, called)
	require.Contains(t, out.String(), "removed local credentials: true")
}

func TestAuthLogout_RevokeAllDevices_RevokesThenClearsStoredCredentials(t *testing.T) {
	testSetup(t)
	setFlag(t, &flagAddr, testAddr)

	store := newMemStore()
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       testNode(t),
		Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
	}))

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

	creds, err := store.Load()
	require.NoError(t, err)
	require.Empty(t, creds.All())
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

// A credential this release cannot read is still a credential,
// so the user is told how to clear it rather than that nothing is stored.
func TestAuthStatus_CredentialsItCannotRead_NameTheRemedy(t *testing.T) {
	testSetup(t)

	cmd := NewAuthCmd(stubStore(unreadableStore{err: credstore.ErrUnreadable}))
	cmd.SetArgs([]string{"status"})

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})

	err := cmd.ExecuteContext(context.Background())
	require.ErrorIs(t, err, errCredentialsUnreadable)
	require.NotErrorIs(t, err, auth.ErrNotSignedIn)
	require.NotContains(t, out.String(), "Not signed in")
}

func TestAuthStatus_SignedInRendersIdentity(t *testing.T) {
	testSetup(t)
	setFlag(t, &flagAddr, testAddr)

	store := newMemStore()
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       testNode(t),
		Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
	}))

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

// Clearing every node needs no address, because the store names the nodes.
func TestAuthLogout_AllNodes_ClearsEveryStoredNode(t *testing.T) {
	testSetup(t)

	store := newMemStore()
	for _, raw := range []string{"https://alpha.example.com", "https://beta.example.com"} {
		require.NoError(t, store.Save(credstore.NodeCredential{
			Addr:       mustParseAddr(t, raw),
			Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
		}))
	}

	cmd := NewAuthCmd(stubStore(store))
	cmd.SetArgs([]string{"logout", "--all-nodes"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	require.NoError(t, cmd.ExecuteContext(context.Background()))

	// No revocation was asked for, so the message must not claim a server session was invalidated.
	require.Contains(t, out.String(), "Signed out: local credentials removed for all nodes")
	require.NotContains(t, out.String(), "revoked")

	creds, err := store.Load()
	require.NoError(t, err)
	require.Empty(t, creds.All())
}

// Clearing every node without --revoke contacts no server,
// so no client is built for the nodes being signed out of.
func TestAuthLogout_AllNodes_WithoutRevokeBuildsNoClient(t *testing.T) {
	testSetup(t)

	store := newMemStore()
	for _, raw := range []string{"https://alpha.example.com", "https://beta.example.com"} {
		require.NoError(t, store.Save(credstore.NodeCredential{
			Addr:       mustParseAddr(t, raw),
			Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
		}))
	}

	built := 0
	clients := WithAuthClient(func(node.Addr, node.ConnectionPolicy) auth.Client {
		built++

		return &stubAuthClient{}
	})

	cmd := NewAuthCmd(stubStore(store), clients)
	cmd.SetArgs([]string{"logout", "--all-nodes"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	require.NoError(t, cmd.ExecuteContext(context.Background()))
	require.Zero(t, built)
}

// Clearing every node is a plain request, so an address the environment put on the flag does not block it.
func TestAuthLogout_AllNodes_OverridesAnAddr(t *testing.T) {
	testSetup(t)

	setFlag(t, &flagAddr, testAddr)

	store := newMemStore()
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       mustParseAddr(t, "https://alpha.example.com"),
		Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
	}))

	cmd := NewAuthCmd(stubStore(store))
	cmd.SetArgs([]string{"logout", "--all-nodes"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	require.NoError(t, cmd.ExecuteContext(context.Background()))

	creds, err := store.Load()
	require.NoError(t, err)
	require.Empty(t, creds.Addrs(), "every node is cleared")
}

// An address cq cannot parse still names no node under --all-nodes,
// so the sign-out a user is told to run must not depend on reading it.
func TestAuthLogout_AllNodes_IgnoresAnAddressItCannotParse(t *testing.T) {
	testSetup(t)

	setFlag(t, &flagAddr, "https://example.com?x=1")

	store := newMemStore()
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       mustParseAddr(t, "https://alpha.example.com"),
		Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
	}))

	cmd := NewAuthCmd(stubStore(store))
	cmd.SetArgs([]string{"logout", "--all-nodes"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	require.NoError(t, cmd.ExecuteContext(context.Background()))

	creds, err := store.Load()
	require.NoError(t, err)
	require.Empty(t, creds.Addrs(), "every node is cleared")
}

// Users are told to run this once after upgrading, so running it again must not fail.
func TestAuthLogout_AllNodes_NothingStoredIsNotAnError(t *testing.T) {
	testSetup(t)

	cmd := NewAuthCmd(stubStore(newMemStore()))
	cmd.SetArgs([]string{"logout", "--all-nodes"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	require.NoError(t, cmd.ExecuteContext(context.Background()))
	require.Contains(t, out.String(), "Signed out")
}

func TestAuthLogout_AllNodesWithRevoke_RevokesEveryNodeThenClears(t *testing.T) {
	testSetup(t)

	store := newMemStore()
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       mustParseAddr(t, "https://alpha.example.com"),
		Credential: credstore.Credential{SessionJWT: "a"},
	}))
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       mustParseAddr(t, "https://beta.example.com"),
		Credential: credstore.Credential{SessionJWT: "b"},
	}))

	var revoked []string

	cmd := NewAuthCmd(stubStore(store), stubClient(&stubAuthClient{
		logout: func(_ context.Context, jwt string, _ bool) error {
			revoked = append(revoked, jwt)

			return nil
		},
	}))
	cmd.SetArgs([]string{"logout", "--all-nodes", "--revoke"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	require.NoError(t, cmd.ExecuteContext(context.Background()))
	require.ElementsMatch(t, []string{"a", "b"}, revoked)
	require.Contains(t, out.String(), "Signed out: local credentials removed for all nodes")

	creds, err := store.Load()
	require.NoError(t, err)
	require.Empty(t, creds.All())
}

// A node that refuses keeps its credentials so the user can retry, which also rules out clearing the store whole.
func TestAuthLogout_AllNodesWithRevoke_ANodeThatRefusesKeepsItsCredentials(t *testing.T) {
	testSetup(t)

	store := newMemStore()
	alpha := mustParseAddr(t, "https://alpha.example.com")
	beta := mustParseAddr(t, "https://beta.example.com")
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       alpha,
		Credential: credstore.Credential{SessionJWT: "a"},
	}))
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       beta,
		Credential: credstore.Credential{SessionJWT: "b"},
	}))

	cmd := NewAuthCmd(
		stubStore(store),
		WithAuthClient(func(addr node.Addr, _ node.ConnectionPolicy) auth.Client {
			return &stubAuthClient{
				logout: func(context.Context, string, bool) error {
					if addr == beta {
						return errors.New("the server refused")
					}

					return nil
				},
			}
		}),
	)
	cmd.SetArgs([]string{"logout", "--all-nodes", "--revoke"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	err := cmd.ExecuteContext(context.Background())
	require.ErrorContains(t, err, "the server refused")
	require.ErrorContains(t, err, beta.String())

	// One node refusing says nothing about the other, so the willing node is still signed out.
	require.Contains(t, out.String(), alpha.String())
	require.NotContains(t, out.String(), "all nodes", "the blind sweep must not run while a credential is kept")

	creds, err := store.Load()
	require.NoError(t, err)
	require.Equal(t, node.Addrs{beta}, creds.Addrs(), "only the node that refused keeps its credentials")
}

// A store that cannot be cleared is reported rather than announced as a successful sign-out.
func TestAuthLogout_AllNodes_AStoreThatCannotBeClearedIsReported(t *testing.T) {
	testSetup(t)

	cmd := NewAuthCmd(stubStore(unreadableStore{err: errors.New("backend boom")}))
	cmd.SetArgs([]string{"logout", "--all-nodes"})

	var out bytes.Buffer
	cmd.SetOut(&out)

	err := cmd.ExecuteContext(context.Background())
	require.ErrorContains(t, err, "backend boom")
	require.NotContains(t, out.String(), "Signed out")
}

// Revocation needs the tokens, so a store whose values do not read as credentials names the remedy,
// which is the same sweep without --revoke.
func TestAuthLogout_AllNodesWithRevoke_AStoreItCannotReadNamesTheRemedy(t *testing.T) {
	testSetup(t)

	cmd := NewAuthCmd(stubStore(unreadableStore{err: credstore.ErrUnreadable, clears: true}))
	cmd.SetArgs([]string{"logout", "--all-nodes", "--revoke"})

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})

	err := cmd.ExecuteContext(context.Background())
	require.ErrorIs(t, err, errCredentialsUnreadable)
	require.NotContains(t, out.String(), "Signed out")
}
