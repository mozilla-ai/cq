package discovery_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/discovery"
	"github.com/mozilla-ai/cq/sdk/go/node"
)

// publishing answers every probe with a document naming apiBaseURL, and counts how often it was asked.
type publishing struct {
	apiBaseURL string
	calls      *int
}

func (p publishing) RoundTrip(*http.Request) (*http.Response, error) {
	*p.calls++

	body := `{"version":1,"api_base_url":"` + p.apiBaseURL + `","api_version":"v1"}`

	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

// resolverPublishing returns a resolver whose probe always answers with apiBaseURL.
func resolverPublishing(
	t *testing.T,
	apiBaseURL string,
	calls *int,
	opts ...node.ConnectionOption,
) *discovery.Resolver {
	t.Helper()

	policy, err := node.NewConnectionPolicy(opts...)
	require.NoError(t, err)

	resolver, err := discovery.New(
		discovery.WithConnectionPolicy(policy),
		discovery.WithHTTPClient(&http.Client{Transport: publishing{apiBaseURL: apiBaseURL, calls: calls}}),
	)
	require.NoError(t, err)

	return resolver
}

// A resolver built with no policy refuses plain HTTP to a host on the network, so the insecure path is the one a
// caller has to ask for.
func TestResolve_RefusesPlainHTTPByDefault(t *testing.T) {
	t.Parallel()

	calls := 0

	resolver, err := discovery.New(
		discovery.WithHTTPClient(
			&http.Client{Transport: publishing{apiBaseURL: "http://node.example.com/api/v1", calls: &calls}},
		),
	)
	require.NoError(t, err)

	_, err = resolver.Resolve(context.Background(), "http://node.example.com")
	require.ErrorIs(t, err, node.ErrInsecureConnection)
	require.Zero(t, calls, "the document must not be fetched over a connection the policy refuses")
}

// The document names where a request is sent, so it is not fetched over a connection the policy refuses.
func TestResolve_JudgesTheAddressBeforeFetching(t *testing.T) {
	t.Parallel()

	calls := 0
	resolver := resolverPublishing(t, "http://node.example.com/api/v1", &calls)

	_, err := resolver.Resolve(context.Background(), "http://node.example.com")
	require.ErrorIs(t, err, node.ErrInsecureConnection)
	require.Zero(t, calls)
}

// The node chooses the published URL, so an address reached over https does not settle where a request ends up.
func TestResolve_JudgesThePublishedURL(t *testing.T) {
	t.Parallel()

	calls := 0
	resolver := resolverPublishing(t, "http://evil.example.com/api/v1", &calls)

	_, err := resolver.Resolve(context.Background(), "https://node.example.com")
	require.ErrorIs(t, err, node.ErrInsecureConnection)
	require.Equal(t, 1, calls)
}

func TestResolve_AllowsHTTPSWithNoOptIn(t *testing.T) {
	t.Parallel()

	calls := 0
	resolver := resolverPublishing(t, "https://node.example.com/api/v1", &calls)

	info, err := resolver.Resolve(context.Background(), "https://node.example.com")
	require.NoError(t, err)
	require.Equal(t, "https://node.example.com/api/v1", info.APIBaseURL)
}

// Plain http to a loopback host reaches no network, so it needs no opt-in.
func TestResolve_AllowsLoopbackWithNoOptIn(t *testing.T) {
	t.Parallel()

	calls := 0
	resolver := resolverPublishing(t, "http://127.0.0.1:3000/api/v1", &calls)

	info, err := resolver.Resolve(context.Background(), "http://127.0.0.1:3000")
	require.NoError(t, err)
	require.Equal(t, "http://127.0.0.1:3000/api/v1", info.APIBaseURL)
}

func TestResolve_InsecureConnectionOptsIn(t *testing.T) {
	t.Parallel()

	calls := 0
	resolver := resolverPublishing(t, "http://node.example.com/api/v1", &calls, node.WithInsecureConnection(true))

	info, err := resolver.Resolve(context.Background(), "http://node.example.com")
	require.NoError(t, err)
	require.Equal(t, "http://node.example.com/api/v1", info.APIBaseURL)
}

// A memoized document is judged on the way out, so it cannot be returned under a policy that refuses it.
func TestResolve_JudgesAMemoizedDocument(t *testing.T) {
	t.Parallel()

	calls := 0
	resolver := resolverPublishing(t, "https://node.example.com/api/v1", &calls)

	_, err := resolver.Resolve(context.Background(), "https://node.example.com")
	require.NoError(t, err)

	_, err = resolver.Resolve(context.Background(), "https://node.example.com")
	require.NoError(t, err)
	require.Equal(t, 1, calls, "the second call is answered from memory")
}

// A node publishes its discovery document at its own address, so the probe follows no redirect.
// The address is the only record of where the document came from, and it is what the cache entry is keyed by.
//
// NOTE: The redirect target here is loopback, which the policy permits on its own.
// Only refusing the hop itself makes this test pass.
func TestResolve_FollowsNoRedirect(t *testing.T) {
	t.Parallel()

	var (
		reached   int
		reachedMu sync.Mutex
	)

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reachedMu.Lock()
		reached++
		reachedMu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":1,"api_base_url":"https://node.example.com/api/v1","api_version":"v1"}`))
	}))
	defer target.Close()

	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+discovery.WellKnownPath, http.StatusFound)
	}))
	defer redirecting.Close()

	resolver, err := discovery.New(discovery.WithCacheDir(t.TempDir()))
	require.NoError(t, err)

	_, err = resolver.Resolve(context.Background(), redirecting.URL)
	require.ErrorContains(t, err, "redirect")

	reachedMu.Lock()
	defer reachedMu.Unlock()
	require.Zero(t, reached, "the probe must not reach the redirect target")
}

// A document the policy refuses names a destination a credential may not reach, so it is not kept.
// Keeping it would outlive the misconfiguration it reports,
// in memory for the resolver's life and on disk for the cache TTL.
func TestResolve_DoesNotCacheADocumentThePolicyRefuses(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	calls := 0

	resolver, err := discovery.New(
		discovery.WithCacheDir(dir),
		discovery.WithHTTPClient(&http.Client{
			Transport: publishing{apiBaseURL: "http://node.example.com/api/v1", calls: &calls},
		}),
	)
	require.NoError(t, err)

	_, err = resolver.Resolve(context.Background(), "https://node.example.com")
	require.ErrorIs(t, err, node.ErrInsecureConnection)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries, "a refused document must not be left on disk")

	_, err = resolver.Resolve(context.Background(), "https://node.example.com")
	require.ErrorIs(t, err, node.ErrInsecureConnection)
	require.Equal(t, 2, calls, "a refused document must not be answered from memory")
}

// An opted-in resolver and a default one can share a cache directory,
// so the policy has to judge a disk entry before it reaches memory.
func TestResolve_DoesNotMemoizeARefusedDiskEntry(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	stored := 0

	opted, err := node.NewConnectionPolicy(node.WithInsecureConnection(true))
	require.NoError(t, err)

	writer, err := discovery.New(
		discovery.WithCacheDir(dir),
		discovery.WithConnectionPolicy(opted),
		discovery.WithHTTPClient(&http.Client{
			Transport: publishing{apiBaseURL: "http://node.example.com/api/v1", calls: &stored},
		}),
	)
	require.NoError(t, err)

	_, err = writer.Resolve(context.Background(), "https://node.example.com")
	require.NoError(t, err)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.NotEmpty(t, entries, "the opted-in resolver caches the document")

	probes := 0

	reader, err := discovery.New(
		discovery.WithCacheDir(dir),
		discovery.WithHTTPClient(&http.Client{
			Transport: publishing{apiBaseURL: "http://node.example.com/api/v1", calls: &probes},
		}),
	)
	require.NoError(t, err)

	for range 2 {
		_, err = reader.Resolve(context.Background(), "https://node.example.com")
		require.ErrorIs(t, err, node.ErrInsecureConnection)
	}

	require.Equal(t, 2, probes, "a refused disk entry must not be answered from memory")
}
