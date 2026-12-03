package credstore

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/node"
)

// memBlobs is an in-memory blobStore for exercising keyedStore directly.
type memBlobs struct {
	blob string

	// loadErr, when set, is returned by load in place of the stored value,
	// standing in for a backend that is unreachable rather than empty.
	loadErr error

	deletes int
	loads   int
	saves   int
}

func (m *memBlobs) delete() error {
	m.blob = ""
	m.deletes++

	return nil
}

func (m *memBlobs) load() (string, error) {
	m.loads++

	if m.loadErr != nil {
		return "", m.loadErr
	}

	return m.blob, nil
}

func (m *memBlobs) save(blob string) error {
	m.blob = blob
	m.saves++

	return nil
}

// newTestStore returns a keyedStore over an in-memory backend.
func newTestStore() (*keyedStore, *memBlobs) {
	blobs := &memBlobs{}

	return &keyedStore{blobs: blobs}, blobs
}

func TestKeyedStore_SaveThenLoad_RoundtripsPerNode(t *testing.T) {
	store, _ := newTestStore()
	addr := mustParseAddr(t, testAddr)

	want := Credentials{SessionJWT: "jwt-value", Username: "alice"}
	require.NoError(t, store.Save(addr, want))

	sessions, err := store.Load()
	require.NoError(t, err)

	got, ok := sessions[addr]
	require.True(t, ok)
	require.Equal(t, want, got)
}

// This is the defect the keying exists to remove:
// a lookup for a node the user never signed in to must miss rather than hand back another node's token.
func TestKeyedStore_Load_MissesForANodeNeverSignedInTo(t *testing.T) {
	store, _ := newTestStore()

	require.NoError(t, store.Save(mustParseAddr(t, testAddr), Credentials{SessionJWT: "jwt-value"}))

	sessions, err := store.Load()
	require.NoError(t, err)

	_, ok := sessions[mustParseAddr(t, "https://evil.example.com")]
	require.False(t, ok)
}

func TestKeyedStore_Save_KeepsTheOtherNodes(t *testing.T) {
	store, _ := newTestStore()
	first := mustParseAddr(t, "https://a.example.com")
	second := mustParseAddr(t, "https://b.example.com")

	require.NoError(t, store.Save(first, Credentials{SessionJWT: "first"}))
	require.NoError(t, store.Save(second, Credentials{SessionJWT: "second"}))

	sessions, err := store.Load()
	require.NoError(t, err)
	require.Equal(t, 2, len(sessions))

	got, ok := sessions[first]
	require.True(t, ok)
	require.Equal(t, "first", got.SessionJWT)
}

func TestKeyedStore_Save_ReplacesTheCredentialsForOneNode(t *testing.T) {
	store, _ := newTestStore()
	addr := mustParseAddr(t, testAddr)

	require.NoError(t, store.Save(addr, Credentials{SessionJWT: "old"}))
	require.NoError(t, store.Save(addr, Credentials{SessionJWT: "new"}))

	sessions, err := store.Load()
	require.NoError(t, err)
	require.Equal(t, 1, len(sessions))

	got, _ := sessions[addr]
	require.Equal(t, "new", got.SessionJWT)
}

func TestKeyedStore_Save_RejectsAnAddressNamingNoNode(t *testing.T) {
	store, blobs := newTestStore()

	require.ErrorIs(t, store.Save(node.Addr{}, Credentials{SessionJWT: "j"}), errNoNode)
	require.Zero(t, blobs.saves)
}

func TestKeyedStore_Delete_RemovesOnlyTheNamedNode(t *testing.T) {
	store, _ := newTestStore()
	first := mustParseAddr(t, "https://a.example.com")
	second := mustParseAddr(t, "https://b.example.com")

	require.NoError(t, store.Save(first, Credentials{SessionJWT: "first"}))
	require.NoError(t, store.Save(second, Credentials{SessionJWT: "second"}))

	cleared, err := store.Delete(first)
	require.NoError(t, err)
	require.True(t, cleared)

	sessions, err := store.Load()
	require.NoError(t, err)
	require.Equal(t, node.Addrs{second}, sessions.Nodes())
}

func TestKeyedStore_Delete_RemovesTheWholeValueWithTheLastNode(t *testing.T) {
	store, blobs := newTestStore()
	addr := mustParseAddr(t, testAddr)

	require.NoError(t, store.Save(addr, Credentials{SessionJWT: "j"}))

	cleared, err := store.Delete(addr)
	require.NoError(t, err)
	require.True(t, cleared)
	require.Equal(t, 1, blobs.deletes)
	require.Empty(t, blobs.blob)
}

func TestKeyedStore_Delete_ReportsNothingClearedWhenAbsent(t *testing.T) {
	store, _ := newTestStore()

	cleared, err := store.Delete(mustParseAddr(t, testAddr))
	require.NoError(t, err)
	require.False(t, cleared)
}

func TestKeyedStore_Delete_ReportsNothingClearedForAnotherNode(t *testing.T) {
	store, _ := newTestStore()

	require.NoError(t, store.Save(mustParseAddr(t, "https://a.example.com"), Credentials{SessionJWT: "j"}))

	cleared, err := store.Delete(mustParseAddr(t, "https://b.example.com"))
	require.NoError(t, err)
	require.False(t, cleared)
}

// A value this release cannot read still holds a credential,
// so the command that exists to destroy one must clear it and say so.
func TestKeyedStore_Delete_ClearsAValueItCannotRead(t *testing.T) {
	for _, tc := range []struct {
		name string
		blob string
	}{
		{name: "the single-credential shape", blob: `{"session_jwt":"j","username":"alice"}`},
		{name: "a key that is not a node address", blob: `{"not-a-node":{"session_jwt":"j"}}`},
		{name: "a value that is not an object", blob: `["j"]`},
		{name: "a value that is not JSON", blob: "not json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, blobs := newTestStore()
			blobs.blob = tc.blob

			cleared, err := store.Delete(mustParseAddr(t, testAddr))
			require.NoError(t, err)
			require.True(t, cleared, "a stored credential must not survive a logout")
			require.Equal(t, 1, blobs.deletes)
			require.Empty(t, blobs.blob)
		})
	}
}

func TestKeyedStore_Load_ReportsNoNodesForAValueItCannotRead(t *testing.T) {
	store, blobs := newTestStore()
	blobs.blob = `{"session_jwt":"j","username":"alice"}`

	sessions, err := store.Load()
	require.NoError(t, err)
	require.Zero(t, len(sessions))
	require.Empty(t, sessions.Nodes())
}

// Such a value must not lock the user out of signing in again.
func TestKeyedStore_Save_ReplacesAValueItCannotRead(t *testing.T) {
	store, blobs := newTestStore()
	blobs.blob = `{"session_jwt":"j","username":"alice"}`
	addr := mustParseAddr(t, testAddr)

	require.NoError(t, store.Save(addr, Credentials{SessionJWT: "fresh"}))

	sessions, err := store.Load()
	require.NoError(t, err)
	require.Equal(t, node.Addrs{addr}, sessions.Nodes())
}

// A backend that failed to answer says nothing about what is stored, so no method may act as though it were empty.
func TestKeyedStore_BackendFailurePropagates(t *testing.T) {
	want := errors.New("backend boom")
	addr := mustParseAddr(t, testAddr)

	t.Run("Load", func(t *testing.T) {
		store, blobs := newTestStore()
		blobs.loadErr = want

		_, err := store.Load()
		require.ErrorIs(t, err, want)
	})

	t.Run("Save", func(t *testing.T) {
		store, blobs := newTestStore()
		blobs.loadErr = want

		require.ErrorIs(t, store.Save(addr, Credentials{SessionJWT: "j"}), want)
		require.Zero(t, blobs.saves, "overwriting after a failed read discards the other nodes")
	})

	t.Run("Delete", func(t *testing.T) {
		store, blobs := newTestStore()
		blobs.loadErr = want

		_, err := store.Delete(addr)
		require.ErrorIs(t, err, want)
		require.Zero(t, blobs.deletes, "a failed read is not evidence that a value may be destroyed")
	})
}

// One read answers the whole question,
// so listing nodes and reading their credentials cannot cost one backend call per node.
func TestKeyedStore_Load_ReadsTheBackendOnce(t *testing.T) {
	store, blobs := newTestStore()

	for _, raw := range []string{"https://a.example.com", "https://b.example.com", "https://c.example.com"} {
		require.NoError(t, store.Save(mustParseAddr(t, raw), Credentials{SessionJWT: "j"}))
	}

	blobs.loads = 0

	sessions, err := store.Load()
	require.NoError(t, err)

	for _, addr := range sessions.Nodes() {
		_, ok := sessions[addr]
		require.True(t, ok)
	}

	require.Equal(t, 1, blobs.loads)
}

func TestKeyedStore_Save_NormalizesTheKey(t *testing.T) {
	store, _ := newTestStore()

	require.NoError(t, store.Save(mustParseAddr(t, "HTTPS://Platform.Example.COM.:443/"), Credentials{SessionJWT: "j"}))

	sessions, err := store.Load()
	require.NoError(t, err)

	_, ok := sessions[mustParseAddr(t, testAddr)]
	require.True(t, ok, "addresses naming the same node must find the same credentials")
}

func TestSessions_ZeroValueHoldsNone(t *testing.T) {
	var sessions Sessions

	require.Zero(t, len(sessions))
	require.Empty(t, sessions.Nodes())

	_, ok := sessions[mustParseAddr(t, testAddr)]
	require.False(t, ok)
}

func TestSessions_NodesAreSortedAToZ(t *testing.T) {
	store, _ := newTestStore()

	for _, raw := range []string{"https://c.example.com", "https://a.example.com", "https://b.example.com"} {
		require.NoError(t, store.Save(mustParseAddr(t, raw), Credentials{SessionJWT: "j"}))
	}

	sessions, err := store.Load()
	require.NoError(t, err)

	want := node.Addrs{
		mustParseAddr(t, "https://a.example.com"),
		mustParseAddr(t, "https://b.example.com"),
		mustParseAddr(t, "https://c.example.com"),
	}
	require.Equal(t, want, sessions.Nodes())
}
