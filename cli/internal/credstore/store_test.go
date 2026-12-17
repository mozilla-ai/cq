package credstore

import (
	"errors"
	"maps"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/node"
)

// memBlobs is a keyed in-memory blobStore for exercising keyedStore directly.
type memBlobs struct {
	records map[string]string

	// loadErr, when set, is returned by loadAll and delete in place of touching the stored values,
	// standing in for a backend that is unreachable rather than empty.
	loadErr error

	// saveErr, when set, is returned by save in place of storing the value.
	saveErr error

	deleteAlls int
	deletes    int
	loads      int
	saves      int
}

func (m *memBlobs) delete(key string) (bool, error) {
	// A backend that reads before it removes cannot destroy a value it failed to read.
	if m.loadErr != nil {
		return false, m.loadErr
	}

	m.deletes++

	if _, held := m.records[key]; !held {
		return false, nil
	}

	delete(m.records, key)

	return true, nil
}

func (m *memBlobs) deleteAll() error {
	m.deleteAlls++
	m.records = nil

	return nil
}

func (m *memBlobs) loadAll() (map[string]string, error) {
	m.loads++

	if m.loadErr != nil {
		return nil, m.loadErr
	}

	return maps.Clone(m.records), nil
}

func (m *memBlobs) save(key string, blob string) error {
	m.saves++

	if m.saveErr != nil {
		return m.saveErr
	}

	if m.records == nil {
		m.records = make(map[string]string, 1)
	}

	m.records[key] = blob

	return nil
}

// newTestStore returns a keyedStore over a keyed in-memory backend.
func newTestStore() (*keyedStore, *memBlobs) {
	blobs := &memBlobs{}

	return &keyedStore{blobs: blobs}, blobs
}

func TestKeyedStore_SaveThenLoad_RoundtripsPerNode(t *testing.T) {
	store, _ := newTestStore()
	addr := mustParseAddr(t, testAddr)

	want := Credential{SessionJWT: "jwt-value", Username: "alice"}
	require.NoError(t, store.Save(NodeCredential{Addr: addr, Credential: want}))

	creds, err := store.Load()
	require.NoError(t, err)

	got, ok := creds.ByAddr(addr)
	require.True(t, ok)
	require.Equal(t, want, got)
}

// This is the defect the keying exists to remove:
// a lookup for a node the user never signed in to must miss rather than hand back another node's token.
func TestKeyedStore_Load_MissesForANodeNeverSignedInTo(t *testing.T) {
	store, _ := newTestStore()

	require.NoError(t, store.Save(NodeCredential{
		Addr:       mustParseAddr(t, testAddr),
		Credential: Credential{SessionJWT: "jwt-value"},
	}))

	creds, err := store.Load()
	require.NoError(t, err)

	_, ok := creds.ByAddr(mustParseAddr(t, "https://evil.example.com"))
	require.False(t, ok)
}

func TestKeyedStore_Save_KeepsTheOtherNodes(t *testing.T) {
	store, _ := newTestStore()
	first := mustParseAddr(t, "https://a.example.com")
	second := mustParseAddr(t, "https://b.example.com")

	require.NoError(t, store.Save(NodeCredential{Addr: first, Credential: Credential{SessionJWT: "first"}}))
	require.NoError(t, store.Save(NodeCredential{Addr: second, Credential: Credential{SessionJWT: "second"}}))

	creds, err := store.Load()
	require.NoError(t, err)
	require.Len(t, creds.All(), 2)

	got, ok := creds.ByAddr(first)
	require.True(t, ok)
	require.Equal(t, "first", got.SessionJWT)
}

func TestKeyedStore_Save_ReplacesTheCredentialsForOneNode(t *testing.T) {
	store, _ := newTestStore()
	addr := mustParseAddr(t, testAddr)

	require.NoError(t, store.Save(NodeCredential{Addr: addr, Credential: Credential{SessionJWT: "old"}}))
	require.NoError(t, store.Save(NodeCredential{Addr: addr, Credential: Credential{SessionJWT: "new"}}))

	creds, err := store.Load()
	require.NoError(t, err)
	require.Len(t, creds.All(), 1)

	got, ok := creds.ByAddr(addr)
	require.True(t, ok)
	require.Equal(t, "new", got.SessionJWT)
}

func TestKeyedStore_Save_RejectsAnAddressNamingNoNode(t *testing.T) {
	store, blobs := newTestStore()

	err := store.Save(NodeCredential{Addr: node.Addr{}, Credential: Credential{SessionJWT: "j"}})
	require.ErrorIs(t, err, errNoNode)
	require.Zero(t, blobs.saves)
}

// A credential with no session token proves no sign-in, so storing one would record a sign-in that never happened.
func TestKeyedStore_Save_RejectsACredentialWithNoSessionToken(t *testing.T) {
	store, blobs := newTestStore()

	err := store.Save(NodeCredential{Addr: mustParseAddr(t, testAddr), Credential: Credential{Username: "alice"}})
	require.ErrorIs(t, err, errNoSessionToken)
	require.Zero(t, blobs.saves)
}

func TestKeyedStore_Delete_RemovesOnlyTheNamedNode(t *testing.T) {
	store, _ := newTestStore()
	first := mustParseAddr(t, "https://a.example.com")
	second := mustParseAddr(t, "https://b.example.com")

	require.NoError(t, store.Save(NodeCredential{Addr: first, Credential: Credential{SessionJWT: "first"}}))
	require.NoError(t, store.Save(NodeCredential{Addr: second, Credential: Credential{SessionJWT: "second"}}))

	cleared, err := store.Delete(first)
	require.NoError(t, err)
	require.True(t, cleared)

	creds, err := store.Load()
	require.NoError(t, err)
	require.Equal(t, node.Addrs{second}, creds.Addrs())
}

func TestKeyedStore_Delete_RemovesTheWholeValueWithTheLastNode(t *testing.T) {
	store, blobs := newTestStore()
	addr := mustParseAddr(t, testAddr)

	require.NoError(t, store.Save(NodeCredential{Addr: addr, Credential: Credential{SessionJWT: "j"}}))

	cleared, err := store.Delete(addr)
	require.NoError(t, err)
	require.True(t, cleared)
	require.Equal(t, 1, blobs.deletes)
	require.Empty(t, blobs.records)
}

func TestKeyedStore_Delete_ReportsNothingClearedWhenAbsent(t *testing.T) {
	store, _ := newTestStore()

	cleared, err := store.Delete(mustParseAddr(t, testAddr))
	require.NoError(t, err)
	require.False(t, cleared)
}

func TestKeyedStore_Delete_ReportsNothingClearedForAnotherNode(t *testing.T) {
	store, _ := newTestStore()

	require.NoError(t, store.Save(NodeCredential{
		Addr:       mustParseAddr(t, "https://a.example.com"),
		Credential: Credential{SessionJWT: "j"},
	}))

	cleared, err := store.Delete(mustParseAddr(t, "https://b.example.com"))
	require.NoError(t, err)
	require.False(t, cleared)
}

// A value held under an address is reachable by that address, whether or not this release can read it.
func TestKeyedStore_Delete_ClearsAValueItCannotReadUnderThatAddress(t *testing.T) {
	for _, tc := range []struct {
		name    string
		records map[string]string
	}{
		{name: "a value that is not credentials", records: map[string]string{testAddr: "not json"}},
		{name: "a value that is not an object", records: map[string]string{testAddr: `["j"]`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, blobs := newTestStore()
			blobs.records = tc.records

			cleared, err := store.Delete(mustParseAddr(t, testAddr))
			require.NoError(t, err)
			require.True(t, cleared, "a stored credential must not survive a logout")
			require.Empty(t, blobs.records)
		})
	}
}

// No address names these, so logging out of one node cannot reach them and DeleteAll is the only route.
func TestKeyedStore_Delete_LeavesAValueNoAddressNames(t *testing.T) {
	for _, tc := range []struct {
		name    string
		records map[string]string
	}{
		{name: "a key that is not a node address", records: map[string]string{"not-a-node": `{"session_jwt":"j"}`}},
		{name: "a key an earlier release wrote", records: map[string]string{"default": `{"session_jwt":"j"}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, blobs := newTestStore()
			blobs.records = tc.records

			cleared, err := store.Delete(mustParseAddr(t, testAddr))
			require.NoError(t, err)
			require.False(t, cleared, "no address names the value, so logging out of one node reports nothing")

			require.NoError(t, store.DeleteAll())
			require.Empty(t, blobs.records)
		})
	}
}

// A store this release cannot read is reported rather than treated as empty, and clearing everything still works.
func TestKeyedStore_AStoreItCannotRead(t *testing.T) {
	store, blobs := newTestStore()
	blobs.loadErr = ErrUnreadable

	sessions, err := store.Load()
	require.ErrorIs(t, err, ErrUnreadable, "a store that cannot be read is not evidence that nothing is stored")
	require.Empty(t, sessions)

	_, err = store.Delete(mustParseAddr(t, testAddr))
	require.ErrorIs(t, err, ErrUnreadable, "an address cannot reach a value the backend could not read")

	require.NoError(t, store.DeleteAll())
	require.Equal(t, 1, blobs.deleteAlls)
}

// A value that does not read as a credential makes the whole store unreadable,
// because what else it holds is unknown.
func TestKeyedStore_Load_RefusesEveryNodeWhenOneCannotBeRead(t *testing.T) {
	store, blobs := newTestStore()

	require.NoError(t, store.Save(NodeCredential{
		Addr:       mustParseAddr(t, "https://a.example.com"),
		Credential: Credential{SessionJWT: "j"},
	}))
	blobs.records["https://b.example.com"] = "not json"

	creds, err := store.Load()
	require.ErrorIs(t, err, ErrUnreadable)
	require.Nil(t, creds, "credentials reported with an error are not usable")
}

func TestKeyedStore_Load_ReportsUnreadableForAValueItCannotRead(t *testing.T) {
	store, blobs := newTestStore()
	blobs.records = map[string]string{testAddr: "not json"}

	creds, err := store.Load()
	require.ErrorIs(t, err, ErrUnreadable)
	require.Nil(t, creds)
}

// The session token is the whole proof of a sign-in, so a credential without one is not a credential.
func TestKeyedStore_Load_ReportsUnreadableForACredentialWithNoSessionToken(t *testing.T) {
	store, blobs := newTestStore()
	blobs.records = map[string]string{testAddr: `{"session_jwt":"","username":"alice"}`}

	creds, err := store.Load()
	require.ErrorIs(t, err, ErrUnreadable)
	require.Nil(t, creds, "a node with no session token must not be reported as signed in")
}

// Such a value must not lock the user out of signing in again.
func TestKeyedStore_Save_ReplacesAValueItCannotRead(t *testing.T) {
	store, blobs := newTestStore()
	blobs.records = map[string]string{"not-a-node": "not json"}
	addr := mustParseAddr(t, testAddr)

	require.NoError(t, store.Save(NodeCredential{Addr: addr, Credential: Credential{SessionJWT: "fresh"}}))
	delete(blobs.records, "not-a-node")

	creds, err := store.Load()
	require.NoError(t, err)
	require.Equal(t, node.Addrs{addr}, creds.Addrs())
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
		blobs.saveErr = want

		err := store.Save(NodeCredential{Addr: addr, Credential: Credential{SessionJWT: "j"}})
		require.ErrorIs(t, err, want)
		require.Empty(t, blobs.records)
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
		require.NoError(t, store.Save(NodeCredential{
			Addr:       mustParseAddr(t, raw),
			Credential: Credential{SessionJWT: "j"},
		}))
	}

	blobs.loads = 0

	creds, err := store.Load()
	require.NoError(t, err)

	for _, addr := range creds.Addrs() {
		_, ok := creds.ByAddr(addr)
		require.True(t, ok)
	}

	require.Equal(t, 1, blobs.loads)
}

func TestKeyedStore_Save_NormalizesTheKey(t *testing.T) {
	store, _ := newTestStore()

	require.NoError(t, store.Save(NodeCredential{
		Addr:       mustParseAddr(t, "HTTPS://Platform.Example.COM.:443/"),
		Credential: Credential{SessionJWT: "j"},
	}))

	creds, err := store.Load()
	require.NoError(t, err)

	_, ok := creds.ByAddr(mustParseAddr(t, testAddr))
	require.True(t, ok, "addresses naming the same node must find the same credentials")
}

func TestNodeCredentials_ZeroValueHoldsNone(t *testing.T) {
	var creds NodeCredentials

	require.Empty(t, creds.All())
	require.Empty(t, creds.Addrs())

	_, ok := creds.ByAddr(mustParseAddr(t, testAddr))
	require.False(t, ok)
}

func TestNodeCredentials_AddrsAreSortedAToZ(t *testing.T) {
	store, _ := newTestStore()

	for _, raw := range []string{"https://c.example.com", "https://a.example.com", "https://b.example.com"} {
		require.NoError(t, store.Save(NodeCredential{
			Addr:       mustParseAddr(t, raw),
			Credential: Credential{SessionJWT: "j"},
		}))
	}

	creds, err := store.Load()
	require.NoError(t, err)

	want := node.Addrs{
		mustParseAddr(t, "https://a.example.com"),
		mustParseAddr(t, "https://b.example.com"),
		mustParseAddr(t, "https://c.example.com"),
	}
	require.Equal(t, want, creds.Addrs())
}

// Clearing everything is needed when the values cannot be read, so it must not consult them.
func TestKeyedStore_DeleteAll_DoesNotReadTheValues(t *testing.T) {
	store, blobs := newTestStore()
	blobs.loadErr = ErrUnreadable

	require.NoError(t, store.DeleteAll())
	require.Equal(t, 0, blobs.loads, "the values are not read")
	require.Equal(t, 1, blobs.deleteAlls)
}
