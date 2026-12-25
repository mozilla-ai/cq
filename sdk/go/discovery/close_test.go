package discovery_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/discovery"
)

// closeCounting counts how often its idle connections are closed.
type closeCounting struct {
	http.RoundTripper
	closed *int
}

func (c closeCounting) CloseIdleConnections() {
	*c.closed++
}

func TestCloseIdleConnections_ClosesATransportTheResolverCreated(t *testing.T) {
	t.Parallel()

	tests := map[string][]discovery.Option{
		"default client":             nil,
		"client without a transport": {discovery.WithHTTPClient(&http.Client{Timeout: 5 * time.Second})},
	}
	for name, opts := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var opened, closed atomic.Int32
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"version":1,"api_base_url":"http://` + r.Host + `/api/v1","api_version":"v1"}`))
			}))
			srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
				switch state {
				case http.StateNew:
					opened.Add(1)
				case http.StateClosed:
					closed.Add(1)
				}
			}
			srv.Start()
			t.Cleanup(srv.Close)

			resolver, err := discovery.New(opts...)
			require.NoError(t, err)
			_, err = resolver.Resolve(context.Background(), srv.URL)
			require.NoError(t, err)
			require.EqualValues(t, 1, opened.Load())
			require.Zero(t, closed.Load())

			resolver.CloseIdleConnections()
			require.Eventually(t, func() bool { return closed.Load() == 1 }, 5*time.Second, 10*time.Millisecond)
		})
	}
}

func TestCloseIdleConnections_LeavesACallersTransportOpen(t *testing.T) {
	t.Parallel()

	closed := 0
	resolver, err := discovery.New(
		discovery.WithHTTPClient(&http.Client{Transport: closeCounting{http.DefaultTransport, &closed}}),
	)
	require.NoError(t, err)

	resolver.CloseIdleConnections()
	require.Zero(t, closed, "the caller owns the transport")
}
