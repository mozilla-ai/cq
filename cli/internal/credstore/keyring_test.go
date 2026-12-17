package credstore

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	gokeyring "github.com/zalando/go-keyring"

	"github.com/mozilla-ai/cq/sdk/go/node"
)

// errMockKeyring is the failure the mock keyring reports for every operation once a test injects it.
var errMockKeyring = errors.New("keyring unavailable")

// heldSecret returns the secret the keyring holds for key, and whether it holds one.
func heldSecret(t *testing.T, key string) (string, bool) {
	t.Helper()

	secret, err := gokeyring.Get(keyringService, keyringAccount(key))
	if errors.Is(err, gokeyring.ErrNotFound) {
		return "", false
	}

	require.NoError(t, err)

	return secret, true
}

// listedKeys returns the keys the listing files name.
func listedKeys(t *testing.T, store *keyringStore) []string {
	t.Helper()

	entries, err := os.ReadDir(store.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	require.NoError(t, err)

	keys := make([]string, 0, len(entries))

	for _, entry := range entries {
		held, readErr := os.ReadFile(filepath.Join(store.dir, entry.Name()))
		require.NoError(t, readErr)

		keys = append(keys, string(held))
	}

	return keys
}

// newMockKeyringStore returns a keyringStore over a mock OS keyring, listing its keys in a directory of its own.
//
// NOTE: The mock replaces a package-level provider in the dependency,
// so a test holding one must not run in parallel with another that does.
func newMockKeyringStore(t *testing.T) *keyringStore {
	t.Helper()

	gokeyring.MockInit()
	t.Cleanup(gokeyring.MockInit)

	store, err := newKeyringStore(t.TempDir())
	require.NoError(t, err)

	return store
}

// testCredentials returns credentials the size of a real session.
func testCredentials(tag string) Credential {
	return Credential{SessionJWT: tag + strings.Repeat("j", 1200), Username: tag}
}

// testNodes returns two distinct node addresses.
func testNodes(t *testing.T) (node.Addr, node.Addr) {
	t.Helper()

	alpha, err := node.ParseAddr("https://alpha.example.com")
	require.NoError(t, err)

	beta, err := node.ParseAddr("https://beta.example.com")
	require.NoError(t, err)

	return alpha, beta
}

func TestKeyringStore_New_RejectsAnEmptyDirectory(t *testing.T) {
	t.Parallel()

	_, err := newKeyringStore("")
	require.Error(t, err)
}

func TestKeyringStore_LoadAll_HoldsNothingUntilOneIsSaved(t *testing.T) {
	store := newMockKeyringStore(t)

	records, err := store.loadAll()
	require.NoError(t, err)
	require.Empty(t, records)
}

func TestKeyringStore_SaveThenLoadAll_Roundtrips(t *testing.T) {
	store := newMockKeyringStore(t)
	require.NoError(t, store.save(testAddr, `{"a":1}`))

	records, err := store.loadAll()
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.JSONEq(t, `{"a":1}`, records[testAddr])
}

func TestKeyringStore_Save_ListsEveryKeyItHolds(t *testing.T) {
	store := newMockKeyringStore(t)
	require.NoError(t, store.save("https://beta.example.com", `{}`))
	require.NoError(t, store.save("https://alpha.example.com", `{}`))

	keys, err := store.storedKeys()
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"https://alpha.example.com", "https://beta.example.com"}, keys)
}

// Saving the same key twice lists it once, so the listing cannot grow without bound.
func TestKeyringStore_Save_ListsAKeyOnce(t *testing.T) {
	store := newMockKeyringStore(t)
	require.NoError(t, store.save(testAddr, `{"a":1}`))
	require.NoError(t, store.save(testAddr, `{"a":2}`))

	keys, err := store.storedKeys()
	require.NoError(t, err)
	require.Equal(t, []string{testAddr}, keys)

	records, err := store.loadAll()
	require.NoError(t, err)
	require.JSONEq(t, `{"a":2}`, records[testAddr], "the second save replaced the first")
}

// The listing outlives the store that wrote it, so a later command reads the keys an earlier one stored.
func TestKeyringStore_StoredKeys_SurviveTheStoreThatWroteThem(t *testing.T) {
	store := newMockKeyringStore(t)
	require.NoError(t, store.save(testAddr, `{}`))

	reopened, err := newKeyringStore(filepath.Dir(store.dir))
	require.NoError(t, err)

	keys, err := reopened.storedKeys()
	require.NoError(t, err)
	require.Equal(t, []string{testAddr}, keys)
}

// A node address holds characters a file name may not, so every shape of key has to come back as it went in.
func TestKeyringStore_StoredKeys_ReturnEveryShapeOfKeyUnchanged(t *testing.T) {
	keys := []string{
		"http://[::1]:3000",
		"http://[fe80::1%25eth0]:8742",
		"http://localhost:3000",
		"https://example.com",
		"https://example.com-x",
		"https://example.com/cq",
		"https://example.com:8742/api",
	}

	store := newMockKeyringStore(t)

	for _, key := range keys {
		require.NoError(t, store.save(key, `{}`))
	}

	stored, err := store.storedKeys()
	require.NoError(t, err)
	require.ElementsMatch(t, keys, stored)
}

// A file another program left in the directory names no key, so it is passed over rather than reported.
func TestKeyringStore_StoredKeys_PassOverAFileItDidNotWrite(t *testing.T) {
	store := newMockKeyringStore(t)
	require.NoError(t, store.save(testAddr, `{}`))
	require.NoError(t, os.WriteFile(filepath.Join(store.dir, "%zz"), nil, credentialsFileMode))

	keys, err := store.storedKeys()
	require.NoError(t, err)
	require.Equal(t, []string{testAddr}, keys)
}

// A key the store lists but the keyring holds no secret for reads as absent.
func TestKeyringStore_LoadAll_SkipsAKeyThatHoldsNothing(t *testing.T) {
	store := newMockKeyringStore(t)
	require.NoError(t, store.save(testAddr, `{"a":1}`))

	// An interrupted save leaves this state. The key is listed and its secret is not held.
	require.NoError(t, gokeyring.Delete(keyringService, keyringAccount(testAddr)))

	records, err := store.loadAll()
	require.NoError(t, err)
	require.Empty(t, records)
}

func TestKeyringStore_LoadAll_AKeyringErrorIsReturned(t *testing.T) {
	store := newMockKeyringStore(t)
	require.NoError(t, store.save(testAddr, `{}`))

	gokeyring.MockInitWithError(errMockKeyring)

	_, err := store.loadAll()
	require.ErrorIs(t, err, errMockKeyring)
}

func TestKeyringStore_DeleteAfterSave_RemovesTheEntry(t *testing.T) {
	store := newMockKeyringStore(t)
	require.NoError(t, store.save(testAddr, `{}`))

	held, err := store.delete(testAddr)
	require.NoError(t, err)
	require.True(t, held)

	_, stillHeld := heldSecret(t, testAddr)
	require.False(t, stillHeld)
	require.Empty(t, listedKeys(t, store))
}

// Removing one of several keys leaves the rest readable.
func TestKeyringStore_Delete_LeavesEveryOtherKey(t *testing.T) {
	store := newMockKeyringStore(t)
	require.NoError(t, store.save(testAddr, `{"a":1}`))
	require.NoError(t, store.save("https://other.example.com", `{"b":2}`))

	_, err := store.delete(testAddr)
	require.NoError(t, err)

	records, err := store.loadAll()
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.JSONEq(t, `{"b":2}`, records["https://other.example.com"])
}

func TestKeyringStore_DeleteWhenAbsent_ReportsNothingHeld(t *testing.T) {
	store := newMockKeyringStore(t)

	held, err := store.delete(testAddr)
	require.NoError(t, err)
	require.False(t, held)
}

// Deleting what is not held reaches the same state, so a repeated delete is safe.
func TestKeyringStore_Delete_IsIdempotent(t *testing.T) {
	store := newMockKeyringStore(t)
	require.NoError(t, store.save(testAddr, `{}`))

	held, err := store.delete(testAddr)
	require.NoError(t, err)
	require.True(t, held)

	held, err = store.delete(testAddr)
	require.NoError(t, err)
	require.False(t, held)
	require.Empty(t, listedKeys(t, store))
}

// An interrupted save leaves a listed key holding no secret, which a later delete unlists.
func TestKeyringStore_Delete_UnlistsAKeyThatHoldsNoSecret(t *testing.T) {
	store := newMockKeyringStore(t)
	require.NoError(t, store.save(testAddr, `{}`))
	require.NoError(t, gokeyring.Delete(keyringService, keyringAccount(testAddr)))

	held, err := store.delete(testAddr)
	require.NoError(t, err)
	require.False(t, held)
	require.Empty(t, listedKeys(t, store))
}

// A save whose secret is refused rolls its own listing back, so it leaves no key listed that holds nothing.
func TestKeyringStore_Save_ARefusedSecretUnlistsTheKeyItAdded(t *testing.T) {
	store := newMockKeyringStore(t)

	gokeyring.MockInitWithError(errMockKeyring)

	require.ErrorIs(t, store.save(testAddr, `{}`), errMockKeyring)
	require.Empty(t, listedKeys(t, store), "the listing this call added is gone")
}

// A refused save must not unlist a key whose secret is already held, or that secret becomes unreachable.
func TestKeyringStore_Save_ARefusedSecretKeepsAKeyAlreadyListed(t *testing.T) {
	store := newMockKeyringStore(t)
	require.NoError(t, store.save(testAddr, `{"a":1}`))

	gokeyring.MockInitWithError(errMockKeyring)

	require.ErrorIs(t, store.save(testAddr, `{"a":2}`), errMockKeyring)
	require.Equal(
		t,
		[]string{testAddr},
		listedKeys(t, store),
		"the key holding the earlier secret stays listed",
	)
}

// The listing is written first, so a listing that cannot be written stores no secret that nothing lists.
func TestKeyringStore_Save_AListingItCannotWriteStoresNoSecret(t *testing.T) {
	store := newMockKeyringStore(t)

	// A file stands where the directory belongs, so the listing cannot be written.
	require.NoError(t, os.WriteFile(store.dir, nil, credentialsFileMode))

	require.Error(t, store.save(testAddr, `{}`))

	_, held := heldSecret(t, testAddr)
	require.False(t, held, "no secret is held that nothing lists")
}

// The secret is removed first, so a removal that is refused leaves the key listed and its secret reachable.
func TestKeyringStore_Delete_ARefusedRemovalLeavesTheKeyListed(t *testing.T) {
	store := newMockKeyringStore(t)
	require.NoError(t, store.save(testAddr, `{}`))

	gokeyring.MockInitWithError(errMockKeyring)

	_, err := store.delete(testAddr)
	require.ErrorIs(t, err, errMockKeyring)
	require.Equal(
		t,
		[]string{testAddr},
		listedKeys(t, store),
		"the key whose secret is still held stays listed",
	)
}

func TestKeyringStore_DeleteAll_RemovesEverySecretAndItsListing(t *testing.T) {
	store := newMockKeyringStore(t)
	require.NoError(t, store.save("https://alpha.example.com", `{}`))
	require.NoError(t, store.save("https://beta.example.com", `{}`))
	require.NoError(t, store.deleteAll())

	records, err := store.loadAll()
	require.NoError(t, err)
	require.Empty(t, records)
	require.Empty(t, listedKeys(t, store))

	for _, key := range []string{"https://alpha.example.com", "https://beta.example.com"} {
		_, held := heldSecret(t, key)
		require.Falsef(t, held, "the keyring holds no secret for %s", key)
	}
}

// Clearing what is not held reaches the same state, so a repeated clear is safe.
func TestKeyringStore_DeleteAll_IsIdempotent(t *testing.T) {
	store := newMockKeyringStore(t)
	require.NoError(t, store.deleteAll())
	require.NoError(t, store.deleteAll())
}

// A user browsing their keyring sees the node address, so the account names the node.
func TestKeyringStore_NamesEachEntryAfterItsNode(t *testing.T) {
	blobs := newMockKeyringStore(t)
	store := &keyedStore{blobs: blobs}
	alpha, beta := testNodes(t)

	require.NoError(t, store.Save(NodeCredential{
		Addr:       alpha,
		Credential: testCredentials("a"),
	}))
	require.NoError(t, store.Save(NodeCredential{
		Addr:       beta,
		Credential: testCredentials("b"),
	}))

	for _, addr := range []node.Addr{alpha, beta} {
		record, held := heldSecret(t, addr.String())
		require.Truef(t, held, "the keyring holds an entry named %s", addr)
		require.Contains(t, keyringAccount(addr.String()), addr.String(), "a browsing user reads the address")
		require.Contains(t, record, "session_jwt", "that entry holds the node's own credentials")
	}
}

// Windows Credential Manager documents its target names as case-insensitive,
// so two addresses that differ only in case must not name one entry between them.
func TestKeyringStore_NamesTwoAddressesApartWhenOnlyTheirCaseDiffers(t *testing.T) {
	t.Parallel()

	lower := keyringAccount("https://node.example.com/a")
	upper := keyringAccount("https://node.example.com/A")

	require.NotEqual(t, strings.ToLower(lower), strings.ToLower(upper))
}

// One record this release cannot read leaves the rest of the store in doubt, so none of it is reported.
func TestKeyringStore_AnUnreadableRecordHidesEveryOther(t *testing.T) {
	blobs := newMockKeyringStore(t)
	store := &keyedStore{blobs: blobs}
	alpha, beta := testNodes(t)
	require.NoError(t, store.Save(NodeCredential{
		Addr:       alpha,
		Credential: testCredentials("a"),
	}))
	require.NoError(t, store.Save(NodeCredential{
		Addr:       beta,
		Credential: testCredentials("b"),
	}))
	require.NoError(t, blobs.save(alpha.String(), "not credentials"))

	creds, err := store.Load()
	require.ErrorIs(t, err, ErrUnreadable)
	require.Nil(t, creds, "credentials reported with an error are not usable")
}

// A value this release cannot read makes the store unreadable, and the address it is held under still reaches it.
func TestKeyringStore_AValueThatIsNotCredentialsIsUnreadable(t *testing.T) {
	blobs := newMockKeyringStore(t)
	store := &keyedStore{blobs: blobs}
	alpha, _ := testNodes(t)
	require.NoError(t, blobs.save(alpha.String(), "not credentials"))

	creds, err := store.Load()
	require.ErrorIs(t, err, ErrUnreadable)
	require.Nil(t, creds)

	cleared, err := store.Delete(alpha)
	require.NoError(t, err)
	require.True(t, cleared)

	_, held := heldSecret(t, alpha.String())
	require.False(t, held, "the value is gone")
	require.Empty(t, listedKeys(t, blobs))
}

// A release that held one unbound credential left it under an account no address names.
func TestKeyringStore_DeleteAll_ClearsAnEntryNoAddressNames(t *testing.T) {
	blobs := newMockKeyringStore(t)
	store := &keyedStore{blobs: blobs}
	alpha, _ := testNodes(t)
	require.NoError(t, gokeyring.Set(keyringService, "default", `{"session_jwt":"j"}`))
	require.NoError(t, blobs.save(alpha.String(), `{"session_jwt":"j"}`))

	require.NoError(t, store.DeleteAll())

	_, held := heldSecret(t, "default")
	require.False(t, held, "the entry no address names is gone")

	_, held = heldSecret(t, alpha.String())
	require.False(t, held)
	require.Empty(t, listedKeys(t, blobs))
}

// Signing in to one node writes only that node's entry, so it cannot discard another's credentials.
func TestKeyringStore_SavingOneNodeLeavesAnotherUntouched(t *testing.T) {
	blobs := newMockKeyringStore(t)
	store := &keyedStore{blobs: blobs}
	alpha, beta := testNodes(t)
	require.NoError(t, store.Save(NodeCredential{
		Addr:       alpha,
		Credential: testCredentials("a"),
	}))

	before, held := heldSecret(t, alpha.String())
	require.True(t, held)

	require.NoError(t, store.Save(NodeCredential{
		Addr:       beta,
		Credential: testCredentials("b"),
	}))

	after, held := heldSecret(t, alpha.String())
	require.True(t, held)
	require.Equal(t, before, after, "alpha's entry is byte-identical after beta signs in")
}

// Clearing the last node leaves no credential anywhere under the service.
func TestKeyringStore_ClearingTheLastNodeLeavesNothing(t *testing.T) {
	blobs := newMockKeyringStore(t)
	store := &keyedStore{blobs: blobs}
	alpha, _ := testNodes(t)
	require.NoError(t, store.Save(NodeCredential{
		Addr:       alpha,
		Credential: testCredentials("a"),
	}))

	cleared, err := store.Delete(alpha)
	require.NoError(t, err)
	require.True(t, cleared)

	_, held := heldSecret(t, alpha.String())
	require.False(t, held)
	require.Empty(t, listedKeys(t, blobs))
}

// Path case is preserved, so two addresses differing only in case name different nodes.
// A case-insensitive filesystem merges file names that differ only in case,
// so the listing names must differ by more than case.
func TestKeyringStore_ListsCaseDistinctKeysSeparately(t *testing.T) {
	store := newMockKeyringStore(t)

	upper := "https://example.com/A"
	lower := "https://example.com/a"

	require.NotEqual(
		t,
		strings.ToLower(filepath.Base(store.path(upper))),
		strings.ToLower(filepath.Base(store.path(lower))),
		"a case-insensitive filesystem must not merge the two listings",
	)

	require.NoError(t, store.save(upper, `{"a":1}`))
	require.NoError(t, store.save(lower, `{"a":2}`))

	require.ElementsMatch(t, []string{upper, lower}, listedKeys(t, store))
}

// An address may be far longer than a file name component,
// so the listing name must stay within the limit however long the address is.
func TestKeyringStore_ListsAKeyTooLongForAFileName(t *testing.T) {
	store := newMockKeyringStore(t)

	key := "https://" + strings.Repeat("a", 251) + ".example.com"

	require.LessOrEqual(t, len(filepath.Base(store.path(key))), 255, "the listing name must fit a file name")

	require.NoError(t, store.save(key, `{"a":1}`))
	require.Equal(t, []string{key}, listedKeys(t, store))
}

// A listing a previous call could not finish holds no key, so a later call writes it rather than accepting it.
func TestKeyringStore_SaveRepairsAnUnfinishedListing(t *testing.T) {
	store := newMockKeyringStore(t)

	require.NoError(t, os.MkdirAll(store.dir, credentialsDirMode))
	require.NoError(t, os.WriteFile(store.path(testAddr), nil, credentialsFileMode))

	require.NoError(t, store.save(testAddr, `{"a":1}`))
	require.Equal(t, []string{testAddr}, listedKeys(t, store), "the key is listed")
}

// A timed-out write outlives the call and may still reach the keyring,
// so unlisting the key would hide a secret the keyring went on to hold.
func TestKeyringStore_SaveKeepsTheListingWhenTheWriteTimesOut(t *testing.T) {
	store := newMockKeyringStore(t)

	gokeyring.MockInitWithError(errKeyringTimeout)

	require.ErrorIs(t, store.save(testAddr, `{"a":1}`), errKeyringTimeout)
	require.Equal(t, []string{testAddr}, listedKeys(t, store), "a write that may still land stays listed")
}
