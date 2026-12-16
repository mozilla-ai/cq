package auth

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/node"

	"github.com/mozilla-ai/cq/cli/internal/credstore"
)

// unreadableStore holds a value this release cannot read, and records what was asked of it,
// so a test can tell a reported clear from an actual one.
type unreadableStore struct {
	cleared bool
	loaded  bool
}

func (s *unreadableStore) Delete(node.Addr) (bool, error) {
	s.cleared = true

	return true, nil
}

func (s *unreadableStore) DeleteAll() error {
	s.cleared = true

	return nil
}

func (s *unreadableStore) Load() (*credstore.NodeCredentials, error) {
	s.loaded = true

	return nil, credstore.ErrUnreadable
}

func (s *unreadableStore) Save(credstore.NodeCredential) error {
	return nil
}

// A store that cannot be read is not evidence that nothing is stored,
// so the failure is reported rather than announced as a successful sign-out.
type failingStore struct {
	err error
}

func (s *failingStore) Delete(node.Addr) (bool, error) {
	return false, s.err
}

func (s *failingStore) DeleteAll() error {
	return s.err
}

func (s *failingStore) Load() (*credstore.NodeCredentials, error) {
	return nil, s.err
}

func (s *failingStore) Save(credstore.NodeCredential) error {
	return s.err
}

// clientFor returns a ClientFor that hands the same client to every node.
func clientFor(c Client) func(node.Addr) Client {
	return func(node.Addr) Client { return c }
}

func TestLogout_RemovesStoredCredentials(t *testing.T) {
	store := newMemStore()
	addr := testNode(t)
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       addr,
		Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
	}))

	out := &bytes.Buffer{}

	require.NoError(t, Logout(context.Background(), out, LogoutConfig{Store: store}, addr))

	creds, err := store.Load()
	require.NoError(t, err)
	require.Empty(t, creds.All())

	require.Contains(t, out.String(), addr.String())
	require.Contains(t, out.String(), "removed local credentials: true")
}

// Only the node named is cleared, so signing out of one does not sign the user out of another.
func TestLogout_KeepsTheOtherNodes(t *testing.T) {
	store := newMemStore()
	addr := testNode(t)
	other := mustParseAddr(t, "https://other.example.com")

	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       addr,
		Credential: credstore.Credential{SessionJWT: "j"},
	}))
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       other,
		Credential: credstore.Credential{SessionJWT: "k"},
	}))

	require.NoError(t, Logout(context.Background(), &bytes.Buffer{}, LogoutConfig{Store: store}, addr))

	creds, err := store.Load()
	require.NoError(t, err)
	require.Equal(t, node.Addrs{other}, creds.Addrs())
}

// An address is not required when only one node holds credentials, because there is nothing to choose between.
func TestLogout_NoAddressClearsTheOnlyNode(t *testing.T) {
	store := newMemStore()
	addr := testNode(t)
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       addr,
		Credential: credstore.Credential{SessionJWT: "j"},
	}))

	require.NoError(t, Logout(context.Background(), &bytes.Buffer{}, LogoutConfig{Store: store}, node.Addr{}))

	creds, err := store.Load()
	require.NoError(t, err)
	require.Empty(t, creds.All())
}

// Guessing which of several nodes to sign out of would clear a session the user did not name.
func TestLogout_NoAddressWithSeveralNodesIsRefused(t *testing.T) {
	store := newMemStore()
	first := mustParseAddr(t, "https://a.example.com")
	second := mustParseAddr(t, "https://b.example.com")

	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       first,
		Credential: credstore.Credential{SessionJWT: "j"},
	}))
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       second,
		Credential: credstore.Credential{SessionJWT: "k"},
	}))

	err := Logout(context.Background(), &bytes.Buffer{}, LogoutConfig{Store: store}, node.Addr{})

	var ambErr *AmbiguousNodeError
	require.ErrorAs(t, err, &ambErr)
	require.Equal(t, node.Addrs{first, second}, ambErr.Addrs)

	creds, loadErr := store.Load()
	require.NoError(t, loadErr)
	require.Equal(t, node.Addrs{first, second}, creds.Addrs(), "a refused sign-out clears nothing")
}

func TestLogout_NotSignedInIsReported(t *testing.T) {
	err := Logout(context.Background(), &bytes.Buffer{}, LogoutConfig{Store: newMemStore()}, node.Addr{})
	require.ErrorIs(t, err, ErrNotSignedIn)
}

func TestLogout_AnAddressHoldingNothingIsReported(t *testing.T) {
	store := newMemStore()
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       testNode(t),
		Credential: credstore.Credential{SessionJWT: "j"},
	}))

	err := Logout(
		context.Background(),
		&bytes.Buffer{},
		LogoutConfig{Store: store},
		mustParseAddr(t, "https://other.example.com"),
	)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrNotSignedIn, "one node is signed in, so this is a wrong address rather than none")
}

// Clearing every node is a plain request, so a named address does not narrow it.
func TestLogout_AllNodesOverridesAnAddress(t *testing.T) {
	store := newMemStore()
	addr := testNode(t)
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       addr,
		Credential: credstore.Credential{SessionJWT: "j"},
	}))

	err := Logout(context.Background(), &bytes.Buffer{}, LogoutConfig{Store: store, AllNodes: true}, addr)
	require.NoError(t, err)

	creds, loadErr := store.Load()
	require.NoError(t, loadErr)
	require.Empty(t, creds.Addrs(), "every node is cleared")
}

func TestLogout_RevokeSuccessClearsCredentials(t *testing.T) {
	store := newMemStore()
	addr := testNode(t)
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       addr,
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

	require.NoError(t, Logout(context.Background(), &bytes.Buffer{}, LogoutConfig{
		Store:            store,
		ClientFor:        clientFor(client),
		ServerRevocation: ServerRevokeAllDevices,
	}, addr))
	require.True(t, called)

	creds, err := store.Load()
	require.NoError(t, err)
	require.Empty(t, creds.All())
}

// A token the server still honours must stay on disk, or the user has no way to ask for the revocation again.
func TestLogout_RevokeFailurePreservesCredentials(t *testing.T) {
	store := newMemStore()
	addr := testNode(t)
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       addr,
		Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
	}))

	client := &stubAuthClient{
		logout: func(context.Context, string, bool) error {
			return errors.New("upstream boom")
		},
	}

	err := Logout(context.Background(), &bytes.Buffer{}, LogoutConfig{
		Store:            store,
		ClientFor:        clientFor(client),
		ServerRevocation: ServerRevokeSession,
	}, addr)
	require.Error(t, err)

	creds, loadErr := store.Load()
	require.NoError(t, loadErr)

	cred, ok := creds.ByAddr(addr)
	require.True(t, ok)
	require.Equal(t, "j", cred.SessionJWT)
}

// A session the server has already invalidated is the outcome a revocation asks for,
// so the retry that follows an earlier failure has to finish rather than refuse forever.
func TestLogout_RevokeExpiredSessionClearsCredentials(t *testing.T) {
	store := newMemStore()
	addr := testNode(t)
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       addr,
		Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
	}))

	client := &stubAuthClient{
		logout: func(context.Context, string, bool) error {
			return ErrSessionExpired
		},
	}

	require.NoError(t, Logout(context.Background(), &bytes.Buffer{}, LogoutConfig{
		Store:            store,
		ClientFor:        clientFor(client),
		ServerRevocation: ServerRevokeSession,
	}, addr))

	creds, err := store.Load()
	require.NoError(t, err)
	require.Empty(t, creds.All())
}

// One node refusing says nothing about the others, so it must not keep their dead tokens on disk.
func TestLogout_AllNodesKeepsOnlyTheNodeThatRefused(t *testing.T) {
	store := newMemStore()
	willing := mustParseAddr(t, "https://a.example.com")
	refusing := mustParseAddr(t, "https://b.example.com")

	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       willing,
		Credential: credstore.Credential{SessionJWT: "j"},
	}))
	require.NoError(t, store.Save(credstore.NodeCredential{
		Addr:       refusing,
		Credential: credstore.Credential{SessionJWT: "k"},
	}))

	err := Logout(context.Background(), &bytes.Buffer{}, LogoutConfig{
		Store: store,
		ClientFor: func(addr node.Addr) Client {
			return &stubAuthClient{
				logout: func(context.Context, string, bool) error {
					if addr == refusing {
						return errors.New("upstream boom")
					}

					return nil
				},
			}
		},
		ServerRevocation: ServerRevokeSession,
		AllNodes:         true,
	}, node.Addr{})
	require.Error(t, err)

	creds, loadErr := store.Load()
	require.NoError(t, loadErr)
	require.Equal(t, node.Addrs{refusing}, creds.Addrs())
}

// Clearing everything is the only route to a store whose values cannot be read, so it must not read them.
func TestLogout_AllNodesClearsAStoreItCannotRead(t *testing.T) {
	store := &unreadableStore{}

	require.NoError(t, Logout(
		context.Background(),
		&bytes.Buffer{},
		LogoutConfig{Store: store, AllNodes: true},
		node.Addr{},
	))

	require.True(t, store.cleared)
	require.False(t, store.loaded, "the values are not read")
}

// Revocation needs the tokens, so it cannot run against a store whose values do not read as credentials.
func TestLogout_AllNodesWithRevocationReportsAStoreItCannotRead(t *testing.T) {
	store := &unreadableStore{}

	err := Logout(context.Background(), &bytes.Buffer{}, LogoutConfig{
		Store:            store,
		ClientFor:        clientFor(&stubAuthClient{}),
		ServerRevocation: ServerRevokeSession,
		AllNodes:         true,
	}, node.Addr{})

	require.ErrorIs(t, err, credstore.ErrUnreadable)
	require.False(t, store.cleared, "a store that could not be read is not cleared behind the user's back")
}

func TestLogout_StoreFailureIsReported(t *testing.T) {
	want := errors.New("backend boom")
	out := &bytes.Buffer{}

	err := Logout(context.Background(), out, LogoutConfig{Store: &failingStore{err: want}}, testNode(t))
	require.ErrorIs(t, err, want)
	require.NotContains(t, out.String(), "Signed out")
}
