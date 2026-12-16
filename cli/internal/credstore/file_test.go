package credstore

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/node"
)

func TestNewFileStore_RejectsEmptyDir(t *testing.T) {
	_, err := newFileStore("")
	require.Error(t, err)
}

func TestFileStore_LoadAll_MissingFileHoldsNothing(t *testing.T) {
	store, err := newFileStore(t.TempDir())
	require.NoError(t, err)

	records, err := store.loadAll()
	require.NoError(t, err)
	require.Empty(t, records)
}

func TestFileStore_SaveThenLoadAll_Roundtrips(t *testing.T) {
	store, err := newFileStore(t.TempDir())
	require.NoError(t, err)

	require.NoError(t, store.save(testAddr, `{"a":1}`))

	records, err := store.loadAll()
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.JSONEq(t, `{"a":1}`, records[testAddr])
}

// Saving one key rewrites the file, so every other key has to survive it.
func TestFileStore_Save_LeavesEveryOtherKey(t *testing.T) {
	store, err := newFileStore(t.TempDir())
	require.NoError(t, err)

	require.NoError(t, store.save(testAddr, `{"a":1}`))
	require.NoError(t, store.save("https://other.example.com", `{"b":2}`))

	records, err := store.loadAll()
	require.NoError(t, err)
	require.JSONEq(t, `{"a":1}`, records[testAddr])
	require.JSONEq(t, `{"b":2}`, records["https://other.example.com"])
}

// The file holds one JSON document, so a value saved as JSON is not stored as quoted text.
func TestFileStore_Save_WritesOneJSONDocument(t *testing.T) {
	dir := t.TempDir()
	store, err := newFileStore(dir)
	require.NoError(t, err)

	require.NoError(t, store.save(testAddr, `{"session_jwt":"token"}`))

	raw, err := os.ReadFile(filepath.Join(dir, credentialsFilename))
	require.NoError(t, err)
	require.Contains(t, string(raw), `"session_jwt": "token"`)
	require.NotContains(t, string(raw), `\"`)
}

// A value that is not JSON would be stored unreadably, so it is refused instead.
func TestFileStore_Save_RefusesAValueThatIsNotJSON(t *testing.T) {
	store, err := newFileStore(t.TempDir())
	require.NoError(t, err)

	require.ErrorContains(t, store.save(testAddr, "not json"), "not JSON")
}

// A file this release cannot read is reported, so the caller can replace it rather than treat it as empty.
func TestFileStore_LoadAll_ReportsAFileThatIsNotJSON(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, credentialsFilename), []byte("not json"), credentialsFileMode))

	store, err := newFileStore(dir)
	require.NoError(t, err)

	_, err = store.loadAll()
	require.ErrorIs(t, err, ErrUnreadable)
}

func TestFileStore_Save_FilePermissionsAre0600(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions not enforced on Windows")
	}

	dir := t.TempDir()
	store, err := newFileStore(dir)
	require.NoError(t, err)

	require.NoError(t, store.save(testAddr, `{}`))

	info, err := os.Stat(filepath.Join(dir, credentialsFilename))
	require.NoError(t, err)
	require.Equal(t, credentialsFileMode, info.Mode().Perm())
}

func TestFileStore_Save_DirectoryCreatedWith0700(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions not enforced on Windows")
	}

	dir := filepath.Join(t.TempDir(), "nested", "cq")
	store, err := newFileStore(dir)
	require.NoError(t, err)

	require.NoError(t, store.save(testAddr, `{}`))

	info, err := os.Stat(dir)
	require.NoError(t, err)
	require.Equal(t, credentialsDirMode, info.Mode().Perm())
}

func TestFileStore_DeleteAfterSave_RemovesTheValue(t *testing.T) {
	store, err := newFileStore(t.TempDir())
	require.NoError(t, err)

	require.NoError(t, store.save(testAddr, `{}`))

	held, err := store.delete(testAddr)
	require.NoError(t, err)
	require.True(t, held)

	records, err := store.loadAll()
	require.NoError(t, err)
	require.Empty(t, records)
}

// Removing the last key removes the file, so no empty document is left behind.
func TestFileStore_DeleteLastKey_RemovesTheFile(t *testing.T) {
	dir := t.TempDir()
	store, err := newFileStore(dir)
	require.NoError(t, err)

	require.NoError(t, store.save(testAddr, `{}`))

	_, err = store.delete(testAddr)
	require.NoError(t, err)

	_, err = os.Stat(filepath.Join(dir, credentialsFilename))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestFileStore_DeleteWhenAbsent_ReportsNothingHeld(t *testing.T) {
	store, err := newFileStore(t.TempDir())
	require.NoError(t, err)

	held, err := store.delete(testAddr)
	require.NoError(t, err)
	require.False(t, held)
}

func TestFileStore_DeleteAll_RemovesEveryKey(t *testing.T) {
	store, err := newFileStore(t.TempDir())
	require.NoError(t, err)

	require.NoError(t, store.save(testAddr, `{}`))
	require.NoError(t, store.save("https://other.example.com", `{}`))
	require.NoError(t, store.deleteAll())

	records, err := store.loadAll()
	require.NoError(t, err)
	require.Empty(t, records)
}

// A file this release cannot read is reported rather than treated as empty, and cleared by clearing everything.
func TestFileStore_AFileItCannotRead(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, credentialsFilename),
		[]byte("not json at all"),
		credentialsFileMode,
	))

	blobs, err := newFileStore(dir)
	require.NoError(t, err)

	store := &keyedStore{blobs: blobs}

	sessions, err := store.Load()
	require.ErrorIs(t, err, ErrUnreadable, "a file that cannot be read is not evidence that nothing is stored")
	require.Empty(t, sessions)

	_, err = store.Delete(mustParseAddr(t, testAddr))
	require.ErrorIs(t, err, ErrUnreadable)

	require.NoError(t, store.DeleteAll())
	require.NoFileExists(t, filepath.Join(dir, credentialsFilename))
}

// A file a previous release wrote keys a credential's own fields where this one keys node addresses.
// Signing in again has to restore access, because a user told to retry has nothing else to try.
func TestKeyedStore_SaveDropsKeysItCannotRead(t *testing.T) {
	dir := t.TempDir()

	require.NoError(t, os.WriteFile(
		filepath.Join(dir, credentialsFilename),
		[]byte(`{"session_jwt":"old","username":"alice"}`),
		credentialsFileMode,
	))

	blobs, err := newFileStore(dir)
	require.NoError(t, err)

	store := &keyedStore{blobs: blobs}
	addr := mustParseAddr(t, testAddr)

	require.NoError(t, store.Save(NodeCredential{
		Addr:       addr,
		Credential: Credential{SessionJWT: "new", Username: "bob"},
	}))

	creds, err := store.Load()
	require.NoError(t, err, "signing in again restores access")
	require.Equal(t, node.Addrs{addr}, creds.Addrs())

	held, ok := creds.ByAddr(addr)
	require.True(t, ok)
	require.Equal(t, "new", held.SessionJWT)
}
