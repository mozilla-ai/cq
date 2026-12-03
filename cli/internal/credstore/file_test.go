package credstore

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewFileStore_RejectsEmptyDir(t *testing.T) {
	_, err := newFileStore("")
	require.Error(t, err)
}

func TestFileStore_Load_MissingFileIsEmpty(t *testing.T) {
	store, err := newFileStore(t.TempDir())
	require.NoError(t, err)

	blob, err := store.load()
	require.NoError(t, err)
	require.Empty(t, blob)
}

func TestFileStore_SaveThenLoad_Roundtrips(t *testing.T) {
	store, err := newFileStore(t.TempDir())
	require.NoError(t, err)

	require.NoError(t, store.save(`{"a":1}`))

	blob, err := store.load()
	require.NoError(t, err)
	require.Equal(t, `{"a":1}`, blob)
}

// The backend stores an opaque value, so it reports back whatever was written without judging its shape.
func TestFileStore_Load_ReturnsAnyStoredBytes(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, credentialsFilename), []byte("not json"), credentialsFileMode))

	store, err := newFileStore(dir)
	require.NoError(t, err)

	blob, err := store.load()
	require.NoError(t, err)
	require.Equal(t, "not json", blob)
}

func TestFileStore_Save_FilePermissionsAre0600(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions not enforced on Windows")
	}

	dir := t.TempDir()
	store, err := newFileStore(dir)
	require.NoError(t, err)

	require.NoError(t, store.save(`{}`))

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

	require.NoError(t, store.save(`{}`))

	info, err := os.Stat(dir)
	require.NoError(t, err)
	require.Equal(t, credentialsDirMode, info.Mode().Perm())
}

func TestFileStore_DeleteAfterSave_RemovesTheValue(t *testing.T) {
	store, err := newFileStore(t.TempDir())
	require.NoError(t, err)

	require.NoError(t, store.save(`{}`))
	require.NoError(t, store.delete())

	blob, err := store.load()
	require.NoError(t, err)
	require.Empty(t, blob)
}

func TestFileStore_DeleteWhenAbsent_NoError(t *testing.T) {
	store, err := newFileStore(t.TempDir())
	require.NoError(t, err)

	require.NoError(t, store.delete())
}
