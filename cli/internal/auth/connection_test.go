package auth

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/discovery"
	"github.com/mozilla-ai/cq/sdk/go/node"
)

// unreachableHost names a host no test resolves, so a request that reaches the network fails in a way that is
// distinguishable from a refusal.
const unreachableHost = "http://cq-node.invalid:8000"

// failingResolver fails every resolution with a plain error.
type failingResolver struct {
	err error
}

// refusingResolver refuses every address the way a resolver built with a strict policy does.
type refusingResolver struct{}

func (f failingResolver) Resolve(_ context.Context, _ string) (discovery.NodeInfo, error) {
	return discovery.NodeInfo{}, f.err
}

func (refusingResolver) Resolve(_ context.Context, _ string) (discovery.NodeInfo, error) {
	return discovery.NodeInfo{}, node.ErrInsecureConnection
}

// requestClient returns an httpClient whose node resolves through resolver.
func requestClient(t *testing.T, addr string, resolver apiResolver) *httpClient {
	t.Helper()

	return &httpClient{
		addr:     mustParseAddr(t, addr),
		http:     &http.Client{Timeout: httpDefaultTimeout},
		resolver: resolver,
	}
}

func TestNewClient_BuildsAResolver(t *testing.T) {
	t.Parallel()

	client, ok := NewClient(mustParseAddr(t, "https://node.example.com"), node.ConnectionPolicy{}).(*httpClient)
	require.True(t, ok)
	require.NotNil(t, client.resolver, "every request resolves the node first")
	require.NotNil(t, client.http.CheckRedirect, "a redirect carrying the token is judged too")
}

func TestNewRequest_BuildsTheURLFromThePublishedBase(t *testing.T) {
	t.Parallel()

	c := requestClient(t, "https://node.example.com", staticResolver{apiBaseURL: "https://node.example.com/api/v1"})

	req, err := c.newRequest(context.Background(), http.MethodGet, "/users/me", nil)
	require.NoError(t, err)
	require.Equal(t, "https://node.example.com/api/v1/users/me", req.URL.String())
}

// Every resolution failure other than a refusal is reported as one, so a refusal is not confused with a node that
// did not answer.
func TestNewRequest_ReportsAFailedResolution(t *testing.T) {
	t.Parallel()

	want := errors.New("document unavailable")
	c := requestClient(t, "https://node.example.com", failingResolver{err: want})

	_, err := c.newRequest(context.Background(), http.MethodGet, "/users/me", nil)
	require.ErrorIs(t, err, want)
	require.NotErrorIs(t, err, node.ErrInsecureConnection)
}

// The resolver judges whether a connection may carry the session token, so a refusal from it has to reach the caller
// rather than be reported as a request that could not be built.
func TestNewRequest_SurfacesARefusalFromTheResolver(t *testing.T) {
	t.Parallel()

	c := requestClient(t, unreachableHost, refusingResolver{})

	_, err := c.newRequest(context.Background(), http.MethodGet, "/users/me", nil)
	require.ErrorIs(t, err, node.ErrInsecureConnection)
}
