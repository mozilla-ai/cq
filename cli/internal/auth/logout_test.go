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

// unreadableStore reports no credentials while counting removals,
// so a test can tell a reported clear from an actual one.
type unreadableStore struct {
	cleared bool
}

func (s *unreadableStore) Delete(node.Addr) (bool, error) {
	s.cleared = true

	return true, nil
}

func (s *unreadableStore) Load() (credstore.Sessions, error) {
	return nil, nil
}

func (s *unreadableStore) Save(node.Addr, credstore.Credentials) error {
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

func (s *failingStore) Load() (credstore.Sessions, error) {
	return nil, s.err
}

func (s *failingStore) Save(node.Addr, credstore.Credentials) error {
	return s.err
}

func TestLogout_RemovesStoredCredentials(t *testing.T) {
	store := newMemStore()
	require.NoError(t, store.Save(testNode(t), credstore.Credentials{SessionJWT: "j", Username: "alice"}))

	out := &bytes.Buffer{}

	require.NoError(t, Logout(context.Background(), LogoutConfig{
		Store: store,
		Node:  testNode(t),
		Out:   out,
	}))

	sessions, err := store.Load()
	require.NoError(t, err)
	require.Zero(t, len(sessions))
	require.Contains(t, out.String(), "local credentials cleared")
}

// Only the node named is cleared, so signing out of one does not sign the user out of another.
func TestLogout_KeepsTheOtherNodes(t *testing.T) {
	store := newMemStore()
	other := mustParseAddr(t, "https://other.example.com")

	require.NoError(t, store.Save(testNode(t), credstore.Credentials{SessionJWT: "j"}))
	require.NoError(t, store.Save(other, credstore.Credentials{SessionJWT: "k"}))

	require.NoError(t, Logout(context.Background(), LogoutConfig{
		Store: store,
		Node:  testNode(t),
		Out:   &bytes.Buffer{},
	}))

	sessions, err := store.Load()
	require.NoError(t, err)
	require.Equal(t, node.Addrs{other}, sessions.Nodes())
}

func TestLogout_NotSignedIn_ReportsAbsence(t *testing.T) {
	store := newMemStore()
	out := &bytes.Buffer{}

	require.NoError(t, Logout(context.Background(), LogoutConfig{
		Store: store,
		Node:  testNode(t),
		Out:   out,
	}))
	require.Contains(t, out.String(), "already absent")
}

func TestLogout_RevokeNotSignedIn_DoesNotRequireClient(t *testing.T) {
	store := newMemStore()
	out := &bytes.Buffer{}

	require.NoError(t, Logout(context.Background(), LogoutConfig{
		Store:  store,
		Node:   testNode(t),
		Revoke: true,
		Out:    out,
	}))
	require.Contains(t, out.String(), "already absent")
}

func TestLogout_RevokeSuccess_ClearsCredentials(t *testing.T) {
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

	out := &bytes.Buffer{}

	require.NoError(t, Logout(context.Background(), LogoutConfig{
		Store:      store,
		Node:       testNode(t),
		Client:     client,
		Revoke:     true,
		AllDevices: true,
		Out:        out,
	}))
	require.True(t, called)
	require.Contains(t, out.String(), "server session revoked on all devices")

	sessions, err := store.Load()
	require.NoError(t, err)
	require.Zero(t, len(sessions))
}

func TestLogout_RevokeFailure_PreservesCredentials(t *testing.T) {
	store := newMemStore()
	require.NoError(t, store.Save(testNode(t), credstore.Credentials{SessionJWT: "j", Username: "alice"}))

	client := &stubAuthClient{
		logout: func(context.Context, string, bool) error {
			return errors.New("upstream boom")
		},
	}

	err := Logout(context.Background(), LogoutConfig{
		Store:  store,
		Node:   testNode(t),
		Client: client,
		Revoke: true,
		Out:    &bytes.Buffer{},
	})
	require.Error(t, err)

	sessions, loadErr := store.Load()
	require.NoError(t, loadErr)

	creds, ok := sessions[testNode(t)]
	require.True(t, ok)
	require.Equal(t, "j", creds.SessionJWT)
}

func TestLogout_RevokeExpiredSession_ClearsCredentials(t *testing.T) {
	store := newMemStore()
	require.NoError(t, store.Save(testNode(t), credstore.Credentials{SessionJWT: "j", Username: "alice"}))

	client := &stubAuthClient{
		logout: func(context.Context, string, bool) error {
			return ErrSessionExpired
		},
	}

	out := &bytes.Buffer{}
	require.NoError(t, Logout(context.Background(), LogoutConfig{
		Store:  store,
		Node:   testNode(t),
		Client: client,
		Revoke: true,
		Out:    out,
	}))
	require.Contains(t, out.String(), "revocation unconfirmed")

	sessions, err := store.Load()
	require.NoError(t, err)
	require.Zero(t, len(sessions))
}

// A value this release cannot read still holds a session token,
// so the command that exists to destroy one must clear it and say what it did not do.
func TestLogout_RevokeWithNoReadableCredentials_StillClears(t *testing.T) {
	store := &unreadableStore{}
	out := &bytes.Buffer{}

	require.NoError(t, Logout(context.Background(), LogoutConfig{
		Store:  store,
		Node:   testNode(t),
		Revoke: true,
		Out:    out,
	}))

	require.True(t, store.cleared, "a revoking logout must clear the stored value")
	require.Contains(t, out.String(), "no readable session to revoke")
	require.NotContains(t, out.String(), "not requested", "revocation was requested on this path")
}

func TestLogout_StoreFailureIsReported(t *testing.T) {
	want := errors.New("backend boom")
	out := &bytes.Buffer{}

	err := Logout(context.Background(), LogoutConfig{
		Store: &failingStore{err: want},
		Node:  testNode(t),
		Out:   out,
	})
	require.ErrorIs(t, err, want)
	require.NotContains(t, out.String(), "Signed out")
}

// A revocation the user asked for is reported even when the local record was already gone,
// so one outcome never swallows the other.
func TestLogout_RevokeIsReportedWhenNothingWasStoredLocally(t *testing.T) {
	store := newMemStore()
	require.NoError(t, store.Save(testNode(t), credstore.Credentials{SessionJWT: "j"}))

	client := &stubAuthClient{
		logout: func(context.Context, string, bool) error {
			// Clear the record behind Logout's back, between its read and its delete,
			// which is the window the fused message used to hide.
			_, err := store.Delete(testNode(t))
			require.NoError(t, err)

			return nil
		},
	}

	out := &bytes.Buffer{}
	require.NoError(t, Logout(context.Background(), LogoutConfig{
		Store:  store,
		Node:   testNode(t),
		Client: client,
		Revoke: true,
		Out:    out,
	}))

	require.Contains(t, out.String(), "server session revoked")
	require.Contains(t, out.String(), "already absent")
}
