package cq

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/env"
)

// openConns counts the connections a server currently holds open.
type openConns struct {
	mu    sync.Mutex
	conns map[net.Conn]struct{}
}

func (o *openConns) track(conn net.Conn, state http.ConnState) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if state == http.StateClosed || state == http.StateHijacked {
		delete(o.conns, conn)

		return
	}
	o.conns[conn] = struct{}{}
}

func (o *openConns) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()

	return len(o.conns)
}

// The discovery probe and the API client each own a transport, so closing the client has to close both pools.
func TestCloseClosesConnectionsToTheRemote(t *testing.T) {
	testClearEnv(t)
	t.Setenv(env.XDGCacheHome, t.TempDir())

	open := &openConns{conns: map[net.Conn]struct{}{}}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/.well-known/cq-node.json" {
			_, _ = fmt.Fprintf(w, `{"version":1,"api_base_url":"http://%s/api/v1","api_version":"v1"}`, r.Host)

			return
		}
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	srv.Config.ConnState = open.track
	srv.Start()
	t.Cleanup(srv.Close)

	c, err := NewClient(WithAddr(srv.URL), WithLocalDBPath(filepath.Join(t.TempDir(), "test.db")))
	require.NoError(t, err)

	_, err = c.Query(context.Background(), QueryParams{Domains: []string{"go"}})
	require.NoError(t, err)
	require.Equal(t, 2, open.count(), "the probe and the API client each keep one idle connection")

	require.NoError(t, c.Close())
	require.Eventually(t, func() bool { return open.count() == 0 }, 5*time.Second, 10*time.Millisecond)
}

// A failed construction returns no client to close, so it must not have opened the store.
func TestNewClientOpensNoStoreWhenDiscoverySetupFails(t *testing.T) {
	testClearEnv(t)
	t.Setenv(env.XDGCacheHome, "")
	// A relative home gives a relative cache directory, which the resolver refuses.
	t.Setenv("HOME", "relative")
	t.Setenv("USERPROFILE", "relative")

	dbPath := filepath.Join(t.TempDir(), "test.db")
	_, err := NewClient(WithAddr("https://node.example.com"), WithLocalDBPath(dbPath))
	require.ErrorContains(t, err, "init discovery resolver")
	require.NoFileExists(t, dbPath)
}
