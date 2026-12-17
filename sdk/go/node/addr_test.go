package node_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/node"
)

// Only a node address carries the cap, so moving it out of the shared character check must not drop it.
func TestParseAddr_RefusesAnAddressOverTheByteCap(t *testing.T) {
	t.Parallel()

	_, err := node.ParseAddr("https://api.example.com/" + strings.Repeat("a", 2100))
	require.ErrorContains(t, err, "2048 bytes or fewer")
}

func TestAddr_IsLoopback_AcceptsLoopbackHosts(t *testing.T) {
	t.Parallel()

	for _, raw := range sharedCases(t).Loopback {
		t.Run(raw, func(t *testing.T) {
			t.Parallel()

			addr, err := node.ParseAddr(raw)
			require.NoError(t, err)
			require.True(t, addr.IsLoopback())
		})
	}
}

// A name under localhost and a legacy numeric address are excluded because resolvers disagree over both,
// so a request to one may leave the machine.
func TestAddr_IsLoopback_RejectsNonLoopbackHosts(t *testing.T) {
	t.Parallel()

	for _, raw := range sharedCases(t).NotLoopback {
		t.Run(raw, func(t *testing.T) {
			t.Parallel()

			addr, err := node.ParseAddr(raw)
			require.NoError(t, err)
			require.False(t, addr.IsLoopback())
		})
	}
}

func TestAddr_IsValid_ReportsWhetherAnAddressNamesANode(t *testing.T) {
	t.Parallel()

	var zero node.Addr

	require.False(t, zero.IsValid())

	parsed, err := node.ParseAddr("https://example.com")
	require.NoError(t, err)
	require.True(t, parsed.IsValid())
}

func TestAddr_String_ZeroValueIsEmpty(t *testing.T) {
	t.Parallel()

	var addr node.Addr

	require.Empty(t, addr.String())
	require.False(t, addr.IsLoopback())
	require.False(t, addr.IsHTTPS())
}

func TestAddr_IsHTTPS(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]bool{
		"https://example.com":   true,
		"https://localhost:300": true,
		"http://example.com":    false,
		"http://localhost:3000": false,
	} {
		t.Run(raw, func(t *testing.T) {
			t.Parallel()

			addr, err := node.ParseAddr(raw)
			require.NoError(t, err)
			require.Equal(t, want, addr.IsHTTPS())
		})
	}
}

func TestAddrs_String(t *testing.T) {
	t.Parallel()

	require.Empty(t, node.Addrs(nil).String())

	first, err := node.ParseAddr("https://a.example.com")
	require.NoError(t, err)

	second, err := node.ParseAddr("https://b.example.com")
	require.NoError(t, err)

	require.Equal(
		t,
		"https://a.example.com, https://b.example.com",
		node.Addrs{first, second}.String(),
	)
}

func TestParseAddr_EquivalentAddressesCompareEqual(t *testing.T) {
	t.Parallel()

	left, err := node.ParseAddr("HTTPS://X.COM.:443/cq/")
	require.NoError(t, err)

	right, err := node.ParseAddr("https://x.com/cq")
	require.NoError(t, err)

	require.Equal(t, left, right)
}

func TestParseAddr_IsIdempotent(t *testing.T) {
	t.Parallel()

	for _, raw := range sharedCases(t).Idempotent {
		t.Run(raw, func(t *testing.T) {
			t.Parallel()

			once, err := node.ParseAddr(raw)
			require.NoError(t, err)

			twice, err := node.ParseAddr(once.String())
			require.NoError(t, err)
			require.Equal(t, once, twice)
		})
	}
}

func TestParseAddr_Normalizes(t *testing.T) {
	t.Parallel()

	for _, tc := range sharedCases(t).Normalized {
		t.Run(tc.Name, func(t *testing.T) {
			t.Parallel()

			addr, err := node.ParseAddr(tc.Raw)
			require.NoError(t, err)
			require.Equal(t, tc.Want, addr.String())
		})
	}
}

func TestParseAddr_Rejects(t *testing.T) {
	t.Parallel()

	for _, tc := range sharedCases(t).Rejected {
		t.Run(tc.Name, func(t *testing.T) {
			t.Parallel()

			_, err := node.ParseAddr(tc.Raw)
			require.Error(t, err)
		})
	}
}
