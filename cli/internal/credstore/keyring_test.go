package credstore

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

// resetKeyringMock initialises the zalando in-memory keyring before each test
// so state from one test does not leak into another.
func resetKeyringMock(t *testing.T) {
	t.Helper()

	keyring.MockInit()
}

func TestKeyringStore_Load_MissingValueIsEmpty(t *testing.T) {
	resetKeyringMock(t)

	store := newKeyringStore()

	blob, err := store.load()
	require.NoError(t, err)
	require.Empty(t, blob)
}

func TestKeyringStore_SaveThenLoad_Roundtrips(t *testing.T) {
	resetKeyringMock(t)

	store := newKeyringStore()
	require.NoError(t, store.save(`{"a":1}`))

	blob, err := store.load()
	require.NoError(t, err)
	require.Equal(t, `{"a":1}`, blob)
}

func TestKeyringStore_DeleteAfterSave_RemovesTheValue(t *testing.T) {
	resetKeyringMock(t)

	store := newKeyringStore()
	require.NoError(t, store.save(`{}`))
	require.NoError(t, store.delete())

	blob, err := store.load()
	require.NoError(t, err)
	require.Empty(t, blob)
}

func TestKeyringStore_DeleteWhenAbsent_NoError(t *testing.T) {
	resetKeyringMock(t)

	store := newKeyringStore()
	require.NoError(t, store.delete())
}

func TestKeyringStore_Save_BackendErrorIsReturned(t *testing.T) {
	want := errors.New("backend boom")

	keyring.MockInitWithError(want)
	t.Cleanup(keyring.MockInit)

	store := newKeyringStore()
	require.ErrorIs(t, store.save(`{}`), want)
}

// A backend that failed to answer says nothing about what is stored,
// so the failure is reported rather than read as an absent value.
func TestKeyringStore_Load_BackendErrorIsReturned(t *testing.T) {
	want := errors.New("backend boom")

	keyring.MockInitWithError(want)
	t.Cleanup(keyring.MockInit)

	store := newKeyringStore()

	blob, err := store.load()
	require.ErrorIs(t, err, want)
	require.Empty(t, blob)
}

// The backend stores an opaque value, so it reports back whatever was written without judging its shape.
func TestKeyringStore_Load_ReturnsAnyStoredValue(t *testing.T) {
	resetKeyringMock(t)

	require.NoError(t, keyring.Set(keyringService, keyringAccount, "not json"))

	store := newKeyringStore()

	blob, err := store.load()
	require.NoError(t, err)
	require.Equal(t, "not json", blob)
}
