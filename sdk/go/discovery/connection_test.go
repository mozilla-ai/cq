package discovery_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestResolve_InsecureTransportOptsIn(t *testing.T) {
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

// The probe decides where a credential is later sent, so a redirect onto a plaintext hop is refused.
// An on-path attacker on that hop would otherwise choose the API base URL the caller then trusts.
func TestResolve_RefusesARedirectOntoAPlaintextHop(t *testing.T) {
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A host on the network, so the hop is one the policy refuses. A loopback target would be permitted.
		http.Redirect(w, r, "http://node.example.com/.well-known/cq-node.json", http.StatusFound)
	}))
	defer redirecting.Close()

	resolver, err := discovery.New(discovery.WithCacheDir(t.TempDir()))
	require.NoError(t, err)

	_, err = resolver.Resolve(context.Background(), redirecting.URL)
	require.ErrorIs(t, err, node.ErrInsecureConnection)
}
