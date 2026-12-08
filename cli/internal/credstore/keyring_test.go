package credstore

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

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

// Windows Credential Manager refuses a value over 2560 bytes, so a longer one is split across accounts.
func TestKeyringStore_SaveThenLoad_RoundtripsAValueLongerThanOneChunk(t *testing.T) {
	resetKeyringMock(t)

	store := newKeyringStore()
	long := strings.Repeat("abcdefghij", keyringChunkBytes/5)
	require.Greater(t, len(long), keyringChunkBytes, "the value must span more than one chunk")

	require.NoError(t, store.save(long))

	blob, err := store.load()
	require.NoError(t, err)
	require.Equal(t, long, blob)
}

// A value shorter than the last would otherwise read back with the old tail still attached.
func TestKeyringStore_SaveShorterValue_LeavesNoTail(t *testing.T) {
	resetKeyringMock(t)

	store := newKeyringStore()
	require.NoError(t, store.save(strings.Repeat("x", keyringChunkBytes*3)))
	require.NoError(t, store.save("short"))

	blob, err := store.load()
	require.NoError(t, err)
	require.Equal(t, "short", blob)
}

// Two nodes with realistic session tokens exceed the Windows limit when held in one value.
func TestKeyringStore_SaveThenLoad_RoundtripsTwoRealisticSessions(t *testing.T) {
	resetKeyringMock(t)

	store := newKeyringStore()
	creds := Credentials{
		SessionJWT:       strings.Repeat("j", 1200),
		SessionExpiresAt: time.Date(2026, time.December, 31, 23, 59, 59, 0, time.UTC),
		Username:         "peter.wilson",
	}

	stored, err := json.MarshalIndent(
		map[string]Credentials{"https://one.example.com": creds, "https://two.example.com": creds},
		"",
		jsonIndent,
	)
	require.NoError(t, err)

	sessions := string(stored)
	require.Greater(t, len(sessions), 2560, "the pair must exceed the Windows limit")

	require.NoError(t, store.save(sessions))

	blob, err := store.load()
	require.NoError(t, err)
	require.Equal(t, sessions, blob)
}

// Every chunk is removed, so a later load reports no value rather than a fragment.
func TestKeyringStore_DeleteAfterSave_RemovesEveryChunk(t *testing.T) {
	resetKeyringMock(t)

	store := newKeyringStore()
	require.NoError(t, store.save(strings.Repeat("y", keyringChunkBytes*2+1)))
	require.NoError(t, store.delete())

	blob, err := store.load()
	require.NoError(t, err)
	require.Empty(t, blob)
}

// The in-memory keyring has no size limit, so round-tripping proves nothing about Windows.
// What the limit needs is that no single account ever holds more than keyringChunkBytes.
func TestKeyringStore_Save_NoAccountExceedsTheChunkSize(t *testing.T) {
	resetKeyringMock(t)

	store := newKeyringStore()
	require.NoError(t, store.save(strings.Repeat("z", keyringChunkBytes*3+7)))

	held := 0

	for n := 0; ; n++ {
		chunk, err := keyring.Get(keyringService, keyringChunkAccount(n))
		if errors.Is(err, keyring.ErrNotFound) {
			break
		}

		require.NoError(t, err)
		require.LessOrEqual(t, len(chunk), keyringChunkBytes, "account %d exceeds what Windows accepts", n)

		held++
	}

	require.Equal(t, 4, held, "a value of this length spans four accounts")
}
