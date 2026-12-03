package node_test

import (
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/env"
	"github.com/mozilla-ai/cq/sdk/go/node"
)

// hop asks policy about one redirect to raw, as net/http would.
func hop(t *testing.T, policy node.ConnectionPolicy, raw string) error {
	t.Helper()

	target, err := url.Parse(raw)
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, raw, nil)
	require.NoError(t, err)
	req.URL = target

	origin, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://node.example.com", nil)
	require.NoError(t, err)

	return policy.CheckRedirect()(req, []*http.Request{origin})
}

// mustPolicy creates a ConnectionPolicy from opts, failing the test when the options are refused.
func mustPolicy(t *testing.T, opts ...node.ConnectionOption) node.ConnectionPolicy {
	t.Helper()

	policy, err := node.NewConnectionPolicy(opts...)
	require.NoError(t, err)

	return policy
}

// A caller that builds no policy must not thereby gain permission to send a credential in clear text.
func TestConnectionPolicy_ZeroValueRefusesPlainHTTPToTheNetwork(t *testing.T) {
	t.Parallel()

	var policy node.ConnectionPolicy

	require.ErrorIs(t, policy.CheckURL("http://node.example.com"), node.ErrInsecureConnection)
	require.NoError(t, policy.CheckURL("https://node.example.com"))
}

// The spellings Go's strconv.ParseBool accepts, which both SDKs read the same way,
// so one variable means one thing everywhere.
func TestNewConnectionPolicy_TheEnvGrammar(t *testing.T) {
	for _, tc := range []struct {
		value   string
		allowed bool
	}{
		{value: "1", allowed: true},
		{value: "t", allowed: true},
		{value: "T", allowed: true},
		{value: "TRUE", allowed: true},
		{value: "true", allowed: true},
		{value: "True", allowed: true},
		{value: "0", allowed: false},
		{value: "f", allowed: false},
		{value: "F", allowed: false},
		{value: "FALSE", allowed: false},
		{value: "false", allowed: false},
		{value: "False", allowed: false},
	} {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv(env.InsecureConnection, tc.value)

			err := mustPolicy(t).CheckURL("http://node.example.com")
			if tc.allowed {
				require.NoError(t, err)

				return
			}

			require.ErrorIs(t, err, node.ErrInsecureConnection)
		})
	}
}

// An address naming no node states no connection, so no opt-in may let a credential cross it.
func TestConnectionPolicy_CheckAddr_RefusesAnAddressNamingNoNode(t *testing.T) {
	t.Parallel()

	var addr node.Addr

	require.ErrorIs(t, mustPolicy(t).CheckAddr(addr), node.ErrInsecureConnection)
	require.ErrorIs(
		t,
		mustPolicy(t, node.WithInsecureConnection(true)).CheckAddr(addr),
		node.ErrInsecureConnection,
	)
}

func TestConnectionPolicy_CheckAddr_WithoutOptIn(t *testing.T) {
	t.Parallel()

	for _, tc := range sharedCases(t).AllowedWithoutOptIn {
		t.Run(tc.Raw, func(t *testing.T) {
			t.Parallel()

			addr, err := node.ParseAddr(tc.Raw)
			require.NoError(t, err)

			err = mustPolicy(t).CheckAddr(addr)
			if tc.Allowed {
				require.NoError(t, err)

				return
			}

			require.ErrorIs(t, err, node.ErrInsecureConnection)
		})
	}
}

// The opt-in widens the rule to plain HTTP on the network and to nothing else.
func TestConnectionPolicy_CheckAddr_WithOptIn(t *testing.T) {
	t.Parallel()

	for _, tc := range sharedCases(t).AllowedWithoutOptIn {
		t.Run(tc.Raw, func(t *testing.T) {
			t.Parallel()

			addr, err := node.ParseAddr(tc.Raw)
			require.NoError(t, err)
			require.NoError(t, mustPolicy(t, node.WithInsecureConnection(true)).CheckAddr(addr))
		})
	}
}

// A destination this package cannot read is one it cannot judge, so it is refused rather than allowed.
func TestConnectionPolicy_CheckURL_RefusesAnUnreadableDestination(t *testing.T) {
	t.Parallel()

	withCredentials := "https://user:pass@api.example.com/api/v1" // pragma: allowlist secret

	for _, raw := range []string{"node.example.com", "", "http://[notanip]", "ftp://node.example.com", withCredentials} {
		t.Run(raw, func(t *testing.T) {
			t.Parallel()

			require.ErrorIs(t, mustPolicy(t).CheckURL(raw), node.ErrInsecureConnection)
		})
	}
}

// A destination carries a path and a query that a node address may not,
// and neither changes the network the request crosses.
func TestConnectionPolicy_CheckURL_JudgesOnlySchemeAndHost(t *testing.T) {
	t.Parallel()

	permitted := []string{
		"https://api.example.com/api/v1",
		"https://api.example.com/api/v1?tenant=acme",
		"https://api.example.com/api/v1#section",
		"http://localhost:3000/api/v1?tenant=acme",
	}

	for _, raw := range permitted {
		t.Run(raw, func(t *testing.T) {
			t.Parallel()

			require.NoError(t, mustPolicy(t).CheckURL(raw))
		})
	}

	refused := "http://api.example.com/api/v1?tenant=acme"
	require.ErrorIs(t, mustPolicy(t).CheckURL(refused), node.ErrInsecureConnection)
}

// Go's own redirect policy copies the Authorization header to any host that matches the first one,
// comparing hostnames and not schemes.
// The policy is asked directly here because a downgrade needs a host on the network, which a test server cannot bind.
func TestConnectionPolicy_Redirect_RefusesADowngradeToAHostOnTheNetwork(t *testing.T) {
	t.Parallel()

	err := hop(t, mustPolicy(t), "http://node.example.com/api/v1/knowledge")
	require.ErrorIs(t, err, node.ErrInsecureConnection)
}

// The policy, not Go's default, is what stops the hop:
// with the default the request is attempted and fails on the network instead.
func TestConnectionPolicy_Redirect_IsWhatRefusesTheHop(t *testing.T) {
	const downgraded = "http://cq-node.invalid:8000/api/v1/knowledge"

	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, downgraded, http.StatusFound)
	}))
	defer origin.Close()

	transport := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // the test server is self-signed
	}

	for _, tc := range []struct {
		name    string
		policy  func(*http.Request, []*http.Request) error
		refused bool
	}{
		{name: "with the policy", policy: mustPolicy(t).CheckRedirect(), refused: true},
		{name: "with Go's default", policy: nil, refused: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{CheckRedirect: tc.policy, Transport: transport}

			req, err := http.NewRequestWithContext(
				t.Context(), http.MethodGet, origin.URL+"/api/v1/knowledge", nil,
			)
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer sentinel") // pragma: allowlist secret

			resp, err := client.Do(req) //nolint:bodyclose // a refused request has no body
			if resp != nil {
				_ = resp.Body.Close()
			}

			require.Error(t, err)
			require.Equal(t, tc.refused, errors.Is(err, node.ErrInsecureConnection))
		})
	}
}

// A redirect that stays protected is followed, so the policy refuses the downgrade rather than redirects in general.
func TestConnectionPolicy_Redirect_FollowsAProtectedHop(t *testing.T) {
	var seenOnSecondHop string

	second := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenOnSecondHop = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer second.Close()

	first := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, second.URL+"/api/v1/knowledge", http.StatusFound)
	}))
	defer first.Close()

	client := &http.Client{
		CheckRedirect: mustPolicy(t).CheckRedirect(),
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // the test servers are self-signed
		},
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, first.URL+"/api/v1/knowledge", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer sentinel") // pragma: allowlist secret

	resp, err := client.Do(req)
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	require.Equal(t, "Bearer sentinel", seenOnSecondHop)
}

// A redirect target has a path and query that a node address may not, so only its scheme and host decide the hop.
func TestConnectionPolicy_Redirect_JudgesOnlySchemeAndHost(t *testing.T) {
	t.Parallel()

	policy := mustPolicy(t)

	require.NoError(t, hop(t, policy, "https://node.example.com/api/v1/knowledge?domains=api&limit=5"))
	require.NoError(t, hop(t, policy, "http://127.0.0.1:3000/api/v1/knowledge?domains=api"))
	require.ErrorIs(
		t,
		hop(t, policy, "http://node.example.com/api/v1/knowledge?domains=api"),
		node.ErrInsecureConnection,
	)
}

func TestConnectionPolicy_Redirect_RefusesANilURL(t *testing.T) {
	t.Parallel()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://node.example.com", nil)
	require.NoError(t, err)
	req.URL = nil

	policy := mustPolicy(t, node.WithInsecureConnection(true))
	require.ErrorIs(t, policy.CheckRedirect()(req, nil), node.ErrInsecureConnection)
}

func TestConnectionPolicy_Redirect_StopsAfterTooManyHops(t *testing.T) {
	t.Parallel()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://node.example.com", nil)
	require.NoError(t, err)

	err = mustPolicy(t).CheckRedirect()(req, make([]*http.Request, 10))
	require.Error(t, err)
	require.Contains(t, strings.ToLower(err.Error()), "redirect")
}

// A value an option supplies wins over the default, and an unreadable variable is an error either way.
// The Python SDK pins the same twelve cases.
func TestNewConnectionPolicy_ASuppliedValueWinsOverTheDefault(t *testing.T) {
	const plain = "http://node.example.com"

	for _, tc := range []struct {
		name     string
		supplied *bool
		env      string
		allowed  bool
		envWrong bool
	}{
		{name: "none supplied, variable unset", env: "", allowed: false},
		{name: "none supplied, variable true", env: "true", allowed: true},
		{name: "none supplied, variable false", env: "false", allowed: false},
		{name: "none supplied, variable unreadable", env: "yeah", envWrong: true},
		{name: "true supplied, variable unset", supplied: ptr(true), env: "", allowed: true},
		{name: "true supplied, variable true", supplied: ptr(true), env: "true", allowed: true},
		{name: "true supplied, variable false", supplied: ptr(true), env: "false", allowed: true},
		{name: "true supplied, variable unreadable", supplied: ptr(true), env: "yeah", envWrong: true},
		{name: "false supplied, variable unset", supplied: ptr(false), env: "", allowed: false},
		{name: "false supplied, variable true", supplied: ptr(false), env: "true", allowed: false},
		{name: "false supplied, variable false", supplied: ptr(false), env: "false", allowed: false},
		{name: "false supplied, variable unreadable", supplied: ptr(false), env: "yeah", envWrong: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(env.InsecureConnection, tc.env)

			var opts []node.ConnectionOption
			if tc.supplied != nil {
				opts = append(opts, node.WithInsecureConnection(*tc.supplied))
			}

			policy, err := node.NewConnectionPolicy(opts...)
			if tc.envWrong {
				require.ErrorContains(t, err, env.InsecureConnection)

				return
			}

			require.NoError(t, err)

			if tc.allowed {
				require.NoError(t, policy.CheckURL(plain))

				return
			}

			require.ErrorIs(t, policy.CheckURL(plain), node.ErrInsecureConnection)
		})
	}
}

// ptr returns a pointer to v, so a case can supply a value or supply none.
func ptr(v bool) *bool {
	return &v
}
