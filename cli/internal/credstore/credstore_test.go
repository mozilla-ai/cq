package credstore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"

	"github.com/mozilla-ai/cq/sdk/go/node"
)

// testAddr is the node most tests store credentials against.
const testAddr = "https://platform.example.com"

func TestNew_WhenKeyringHealthy_ReturnsKeyringBackedStore(t *testing.T) {
	keyring.MockInit()

	store, err := New(t.TempDir())
	require.NoError(t, err)

	require.IsType(t, (*keyringStore)(nil), backendOf(t, store))
}

func TestNew_WhenKeyringBroken_ReturnsFileBackedStore(t *testing.T) {
	keyring.MockInitWithError(errors.New("dbus unavailable"))
	t.Cleanup(keyring.MockInit)

	store, err := New(t.TempDir())
	require.NoError(t, err)

	require.IsType(t, (*fileStore)(nil), backendOf(t, store))
}

func TestNew_FileBackedStore_WritesUnderSuppliedDir(t *testing.T) {
	keyring.MockInitWithError(errors.New("dbus unavailable"))
	t.Cleanup(keyring.MockInit)

	dir := t.TempDir()
	store, err := New(dir)
	require.NoError(t, err)

	require.NoError(t, store.Save(mustParseAddr(t, testAddr), Credentials{SessionJWT: "j", Username: "u"}))

	_, err = os.Stat(filepath.Join(dir, credentialsFilename))
	require.NoError(t, err)
}

func TestNew_RejectsEmptyFileDirWhenKeyringBroken(t *testing.T) {
	keyring.MockInitWithError(errors.New("dbus unavailable"))
	t.Cleanup(keyring.MockInit)

	_, err := New("")
	require.Error(t, err)
}

// backendOf returns the blobStore behind a Store, so a test can assert which backend New selected.
func backendOf(t *testing.T, store Store) blobStore {
	t.Helper()

	keyed, ok := store.(*keyedStore)
	require.True(t, ok, "expected keyedStore, got %T", store)

	return keyed.blobs
}

// mustParseAddr returns raw as a node address, failing the test when it is not one.
func mustParseAddr(t *testing.T, raw string) node.Addr {
	t.Helper()

	addr, err := node.ParseAddr(raw)
	require.NoError(t, err)

	return addr
}
