package auth

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/cli/internal/credstore"
)

func TestStatus_NotSignedInReturnsErrNotSignedIn(t *testing.T) {
	out := &bytes.Buffer{}

	err := Status(out, nil)
	require.ErrorIs(t, err, ErrNotSignedIn)
	require.Contains(t, out.String(), "Not signed in")
}

func TestStatus_SignedInRendersIdentityAndNode(t *testing.T) {
	out := &bytes.Buffer{}

	err := Status(out, []credstore.NodeCredential{{
		Addr:       testNode(t),
		Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
	}})
	require.NoError(t, err)
	require.Contains(t, out.String(), testAddr)
	require.Contains(t, out.String(), "alice")
}

func TestStatus_ReportsEveryNodeGiven(t *testing.T) {
	out := &bytes.Buffer{}

	require.NoError(t, Status(out, []credstore.NodeCredential{
		{
			Addr:       mustParseAddr(t, "https://a.example.com"),
			Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
		},
		{
			Addr:       mustParseAddr(t, "https://b.example.com"),
			Credential: credstore.Credential{SessionJWT: "k", Username: "bob"},
		},
	}))

	rendered := out.String()
	require.Contains(t, rendered, "a.example.com")
	require.Contains(t, rendered, "alice")
	require.Contains(t, rendered, "b.example.com")
	require.Contains(t, rendered, "bob")
	require.Equal(t, 2, strings.Count(rendered, "Signed in:"))
}

func TestStatus_SeparatesEachNodeWithABlankLine(t *testing.T) {
	out := &bytes.Buffer{}

	require.NoError(t, Status(out, []credstore.NodeCredential{
		{
			Addr:       mustParseAddr(t, "https://a.example.com"),
			Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
		},
		{
			Addr:       mustParseAddr(t, "https://b.example.com"),
			Credential: credstore.Credential{SessionJWT: "k", Username: "bob"},
		},
	}))

	rendered := out.String()
	require.Contains(t, rendered, "Signed in: alice\n\nServer:", "one node's lines must not run into the next")
	require.False(t, strings.HasSuffix(rendered, "\n\n"), "the last node leaves no trailing blank line")
}

func TestStatus_RendersExpiryWhenKnown(t *testing.T) {
	out := &bytes.Buffer{}
	expiry := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	require.NoError(t, Status(out, []credstore.NodeCredential{{
		Addr: testNode(t),
		Credential: credstore.Credential{
			SessionJWT:       "j",
			Username:         "alice",
			SessionExpiresAt: expiry,
		},
	}}))
	require.Contains(t, out.String(), expiry.Format(time.RFC3339))
}

func TestStatus_OmitsExpiryWhenZero(t *testing.T) {
	out := &bytes.Buffer{}

	require.NoError(t, Status(out, []credstore.NodeCredential{{
		Addr:       testNode(t),
		Credential: credstore.Credential{SessionJWT: "j", Username: "alice"},
	}}))
	require.NotContains(t, out.String(), "Expires:")
}
