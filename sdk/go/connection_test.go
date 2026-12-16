package cq

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/discovery"
	"github.com/mozilla-ai/cq/sdk/go/node"
)

// unreachableHost names a host no test resolves,
// so a request that reaches the network fails in a way that is distinguishable from a refusal.
const unreachableHost = "http://cq-node.invalid:8000"

// refusingResolver refuses every address the way a resolver built with a strict policy does.
type refusingResolver struct{}

func (refusingResolver) Resolve(_ context.Context, addr string) (discovery.NodeInfo, error) {
	return discovery.NodeInfo{}, fmt.Errorf("%w to %s", node.ErrInsecureConnection, addr)
}

// refusingTransport fails every request the way the redirect policy does when a hop would carry the credential in clear
// text.
type refusingTransport struct{}

func (refusingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, node.ErrInsecureConnection
}

// A refusal from the redirect policy arrives through the HTTP client, on the same return as a network failure,
// so it has to be told apart from one.
func TestRemoteClient_ARefusalFromTheClientIsNotUnreachable(t *testing.T) {
	t.Parallel()

	rc := newRemoteClient(remoteConfig{
		addr:       "https://node.example.com",
		apiKey:     "secret", // pragma: allowlist secret
		resolver:   staticResolver{apiBaseURL: "https://node.example.com/api/v1"},
		timeout:    time.Second,
		connection: mustPolicy(t),
	})
	rc.httpClient.Transport = refusingTransport{}

	_, err := rc.query(context.Background(), QueryParams{})
	require.ErrorIs(t, err, node.ErrInsecureConnection)
	require.NotErrorIs(t, err, errUnreachable, "a refusal is not a remote that may answer later")
}

// mustPolicy creates a ConnectionPolicy from opts, failing the test when the options are refused.
func mustPolicy(t *testing.T, opts ...node.ConnectionOption) node.ConnectionPolicy {
	t.Helper()

	policy, err := node.NewConnectionPolicy(opts...)
	require.NoError(t, err)

	return policy
}

func TestWithInsecureConnection(t *testing.T) {
	t.Parallel()

	withKey := WithAPIKey("secret") // pragma: allowlist secret

	cfg, err := resolveConfig(withKey, WithInsecureConnection(true))
	require.NoError(t, err)
	require.NoError(t, cfg.connection.CheckURL("http://node.example.com"))

	cfg, err = resolveConfig(withKey)
	require.NoError(t, err)
	require.ErrorIs(t, cfg.connection.CheckURL("http://node.example.com"), node.ErrInsecureConnection)
}

// Query carries a failed remote call as a warning, which a caller may never read,
// so a refusal has to be returned instead.
func TestClient_QuerySurfacesARefusal(t *testing.T) {
	c := newTestClientWithRefusingRemote(t)

	_, err := c.Query(context.Background(), QueryParams{})
	require.ErrorIs(t, err, node.ErrInsecureConnection)
}

// Status carries a failed remote call as a warning for the same reason.
func TestClient_StatusSurfacesARefusal(t *testing.T) {
	c := newTestClientWithRefusingRemote(t)

	_, err := c.Status(context.Background())
	require.ErrorIs(t, err, node.ErrInsecureConnection)
}

// Propose refuses rather than storing locally, because a configuration to act on is not a remote that may come back.
func TestClient_ProposeSurfacesARefusal(t *testing.T) {
	c := newTestClientWithRefusingRemote(t)

	_, err := c.Propose(context.Background(), ProposeParams{
		Summary: "Refused", Detail: "D.", Action: "A.", Domains: []string{"api"},
	})
	require.ErrorIs(t, err, node.ErrInsecureConnection)

	var fallback *FallbackError
	require.False(t, errors.As(err, &fallback), "a refusal must not fall back to local storage")
}

// Drain carried a failed push as a per-unit warning and returned a nil error,
// so a refusal reported as N warnings and a zero exit status.
func TestClient_DrainSurfacesARefusal(t *testing.T) {
	// The unit is stored while the client is local-only,
	// because a refusing remote makes Propose return rather than fall back.
	c := newTestClient(t)

	_, err := c.Propose(context.Background(), ProposeParams{
		Summary: "Local", Detail: "D.", Action: "A.", Domains: []string{"api"},
	})
	require.NoError(t, err)

	drainable, err := c.DrainableCount(context.Background())
	require.NoError(t, err)
	require.Positive(t, drainable, "the drain must have something to push")

	c.remote = newRemoteClient(remoteConfig{
		addr:     unreachableHost,
		apiKey:   "secret", // pragma: allowlist secret
		resolver: refusingResolver{},
		timeout:  time.Second,
	})

	_, err = c.Drain(context.Background())
	require.ErrorIs(t, err, node.ErrInsecureConnection)
}

// newTestClientWithRefusingRemote returns a local client whose remote would send a credential over plain HTTP to a host on the
// network.
func newTestClientWithRefusingRemote(t *testing.T) *Client {
	t.Helper()

	c := newTestClient(t)

	c.remote = newRemoteClient(remoteConfig{
		addr:     unreachableHost,
		apiKey:   "secret", // pragma: allowlist secret
		resolver: refusingResolver{},
		timeout:  time.Second,
	})

	return c
}

// A loopback destination is exempt from the encryption rule because the request reaches no network.
// A configured proxy is on the network, so the client the SDK builds must not send such a request through one.
// The address uses the trailing-dot form, which Go's own proxy rules do not exempt,
// so the exemption has to be upheld by the policy rather than inherited.
func TestRemoteClient_ALoopbackRequestDoesNotCrossAProxy(t *testing.T) {
	var (
		proxied   int
		proxiedMu sync.Mutex
	)

	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxiedMu.Lock()
		proxied++
		proxiedMu.Unlock()

		// A valid answer, so a request that crosses the proxy fails only the count below and not the decoder.
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer proxy.Close()

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer target.Close()

	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")

	_, port, err := net.SplitHostPort(strings.TrimPrefix(target.URL, "http://"))
	require.NoError(t, err)

	dotted := "http://localhost.:" + port

	rc := newRemoteClient(remoteConfig{
		addr:       dotted,
		apiKey:     "secret", // pragma: allowlist secret
		resolver:   staticResolver{apiBaseURL: dotted + "/api/v1"},
		timeout:    5 * time.Second,
		connection: mustPolicy(t),
	})

	_, err = rc.query(context.Background(), QueryParams{})
	require.NoError(t, err)

	proxiedMu.Lock()
	defer proxiedMu.Unlock()
	require.Zero(t, proxied, "a loopback request must not reach the proxy")
}
