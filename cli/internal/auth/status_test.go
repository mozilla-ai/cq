package auth

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/node"

	"github.com/mozilla-ai/cq/cli/internal/credstore"
)

// loaded returns the sessions held in store, failing the test when they cannot be read.
func loaded(t *testing.T, store credstore.Store) credstore.Sessions {
	t.Helper()

	sessions, err := store.Load()
	require.NoError(t, err)

	return sessions
}

func TestStatus_NotSignedInReturnsErrNotSignedIn(t *testing.T) {
	store := newMemStore()
	out := &bytes.Buffer{}

	err := Status(StatusConfig{
		Sessions: loaded(t, store),
		Nodes:    node.Addrs{testNode(t)},
		Out:      out,
	})
	require.ErrorIs(t, err, ErrNotSignedIn)
	require.Contains(t, out.String(), "Not signed in")
}

// A node the user holds no credentials for is not signed in, even when another node is.
func TestStatus_NotSignedInToTheNamedNode(t *testing.T) {
	store := newMemStore()
	require.NoError(t, store.Save(testNode(t), credstore.Credentials{SessionJWT: "j", Username: "alice"}))

	out := &bytes.Buffer{}

	err := Status(StatusConfig{
		Sessions: loaded(t, store),
		Nodes:    node.Addrs{mustParseAddr(t, "https://other.example.com")},
		Out:      out,
	})
	require.ErrorIs(t, err, ErrNotSignedIn)
	require.NotContains(t, out.String(), "alice")
}

func TestStatus_SignedInRendersIdentityAndNode(t *testing.T) {
	store := newMemStore()
	require.NoError(t, store.Save(testNode(t), credstore.Credentials{SessionJWT: "j", Username: "alice"}))

	out := &bytes.Buffer{}

	err := Status(StatusConfig{
		Sessions: loaded(t, store),
		Nodes:    node.Addrs{testNode(t)},
		Out:      out,
	})
	require.NoError(t, err)
	require.Contains(t, out.String(), testAddr)
	require.Contains(t, out.String(), "alice")
}

func TestStatus_ReportsEveryNodeGiven(t *testing.T) {
	store := newMemStore()
	first := mustParseAddr(t, "https://a.example.com")
	second := mustParseAddr(t, "https://b.example.com")

	require.NoError(t, store.Save(first, credstore.Credentials{SessionJWT: "j", Username: "alice"}))
	require.NoError(t, store.Save(second, credstore.Credentials{SessionJWT: "k", Username: "bob"}))

	out := &bytes.Buffer{}

	require.NoError(t, Status(StatusConfig{
		Sessions: loaded(t, store),
		Nodes:    node.Addrs{first, second},
		Out:      out,
	}))

	rendered := out.String()
	require.Contains(t, rendered, "a.example.com")
	require.Contains(t, rendered, "alice")
	require.Contains(t, rendered, "b.example.com")
	require.Contains(t, rendered, "bob")
	require.Equal(t, 2, strings.Count(rendered, "Signed in:"))
}

func TestStatus_RendersExpiryWhenKnown(t *testing.T) {
	store := newMemStore()
	expiry := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	require.NoError(t, store.Save(testNode(t), credstore.Credentials{
		SessionJWT:       "j",
		Username:         "alice",
		SessionExpiresAt: expiry,
	}))

	out := &bytes.Buffer{}

	require.NoError(t, Status(StatusConfig{
		Sessions: loaded(t, store),
		Nodes:    node.Addrs{testNode(t)},
		Out:      out,
	}))
	require.Contains(t, out.String(), expiry.Format(time.RFC3339))
}

func TestStatus_OmitsExpiryWhenZero(t *testing.T) {
	store := newMemStore()
	require.NoError(t, store.Save(testNode(t), credstore.Credentials{SessionJWT: "j", Username: "alice"}))

	out := &bytes.Buffer{}

	require.NoError(t, Status(StatusConfig{
		Sessions: loaded(t, store),
		Nodes:    node.Addrs{testNode(t)},
		Out:      out,
	}))
	require.NotContains(t, out.String(), "Expires:")
}
