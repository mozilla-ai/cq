package credstore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	gokeyring "github.com/zalando/go-keyring"

	"github.com/mozilla-ai/cq/sdk/go/node"
)

// testAddr is the node most tests store credentials against.
const testAddr = "https://platform.example.com"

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

func TestNew_WhenKeyringReachable_ReturnsKeyringBackedStore(t *testing.T) {
	gokeyring.MockInit()

	store, err := New(t.TempDir())
	require.NoError(t, err)

	require.IsType(t, (*keyringStore)(nil), backendOf(t, store))
}

func TestNew_KeyringBackedStore_ListsItsNodesUnderSuppliedDir(t *testing.T) {
	gokeyring.MockInit()

	dir := t.TempDir()
	store, err := New(dir)
	require.NoError(t, err)

	addr := mustParseAddr(t, testAddr)
	nc := NodeCredential{
		Addr:       addr,
		Credential: Credential{SessionJWT: "j", Username: "u"},
	}

	require.NoError(t, store.Save(nc))

	_, err = os.Stat(filepath.Join(dir, keyringListingDir))
	require.NoError(t, err)
}

// Both backends write under the directory, so neither can be built without one.
func TestNew_RejectsEmptyFileDirWhenKeyringReachable(t *testing.T) {
	gokeyring.MockInit()

	_, err := New("")
	require.Error(t, err)
}

func TestNew_WhenKeyringBroken_ReturnsFileBackedStore(t *testing.T) {
	gokeyring.MockInitWithError(errors.New("dbus unavailable"))
	t.Cleanup(gokeyring.MockInit)

	store, err := New(t.TempDir())
	require.NoError(t, err)

	require.IsType(t, (*fileStore)(nil), backendOf(t, store))
}

func TestNew_FileBackedStore_WritesUnderSuppliedDir(t *testing.T) {
	gokeyring.MockInitWithError(errors.New("dbus unavailable"))
	t.Cleanup(gokeyring.MockInit)

	dir := t.TempDir()
	store, err := New(dir)
	require.NoError(t, err)

	addr := mustParseAddr(t, testAddr)
	nc := NodeCredential{
		Addr:       addr,
		Credential: Credential{SessionJWT: "j", Username: "u"},
	}
	require.NoError(t, store.Save(nc))

	_, err = os.Stat(filepath.Join(dir, credentialsFilename))
	require.NoError(t, err)
}

func TestNew_RejectsEmptyFileDirWhenKeyringBroken(t *testing.T) {
	gokeyring.MockInitWithError(errors.New("dbus unavailable"))
	t.Cleanup(gokeyring.MockInit)

	_, err := New("")
	require.Error(t, err)
}
