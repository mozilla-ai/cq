package credstore

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	gokeyring "github.com/zalando/go-keyring"
)

const (
	// keyringListingDir is the directory, beneath the one the store is given, that holds the files listing the keys.
	keyringListingDir = "keyring"

	// keyringProbeAccount is the account identifier read to detect whether the keyring is reachable.
	//
	// NOTE: Nothing writes it. No node address can equal it, because every address carries a scheme.
	keyringProbeAccount = "probe"

	// keyringService is the service identifier under which cq stores its credential entries in the OS keyring.
	// Every entry shares it, so one call clears them all, and a user browsing their keyring sees the node
	// address as the account.
	keyringService = "cq"

	// keyringTimeout caps a single keyring operation.
	// Some backends can hang in the underlying syscall, notably D-Bus on WSL.
	keyringTimeout = 3 * time.Second
)

// Compile-time assertion that *keyringStore satisfies blobStore.
var _ blobStore = (*keyringStore)(nil)

// errKeyringTimeout reports a keyring operation that did not finish inside keyringTimeout.
var errKeyringTimeout = errors.New("keyring operation timed out")

// errNoSecret reports a key the keyring holds no secret for.
var errNoSecret = errors.New("the keyring holds no secret for that key")

// keyringStore handles persisting of credentials for multiple cq nodes into the OS provided keyring.
// e.g. Keychain on macOS, Secret Service on Linux, and Credential Manager on Windows.
//
// Every secret value is held under the same service name (keyringService).
// This means that a user browsing their keyring will see the key as the account its secret belongs to and
// clearing the store is a single call that also removes a secret no key names.
//
// NOTE: In the current implementation each node address is listed in a file of its own, under
// a config directory. This is due to limitations in the keyring library and resolved when a release is made
// that contains the following:
// https://github.com/zalando/go-keyring/pull/135
type keyringStore struct {
	// dir is the directory holding the files that list the nodes which have stored keyring secrets.
	dir string
}

// newKeyringStore returns a keyringStore listing stored nodes in a subdirectory of the specified dir.
func newKeyringStore(dir string) (*keyringStore, error) {
	if dir == "" {
		return nil, errors.New("the directory for the stored credentials must not be empty")
	}

	return &keyringStore{dir: filepath.Join(dir, keyringListingDir)}, nil
}

// delete removes the value held for key and reports whether one was held.
func (s *keyringStore) delete(key string) (bool, error) {
	// The secret goes first, so an interruption cannot leave a secret that nothing lists.
	err := keyringCall(func() error {
		return gokeyring.Delete(keyringService, keyringAccount(key))
	})
	if err != nil && !errors.Is(err, errNoSecret) {
		return false, fmt.Errorf("removing the stored credentials: %w", err)
	}

	// An interrupted save can leave a listed key holding no secret, so the listing goes either way.
	if unlistErr := s.unlistKey(key); unlistErr != nil {
		return false, fmt.Errorf("removing the stored credentials: %w", unlistErr)
	}

	if errors.Is(err, errNoSecret) {
		return false, nil
	}

	return true, nil
}

// deleteAll removes every value held, including one no key names.
func (s *keyringStore) deleteAll() error {
	err := keyringCall(func() error {
		return gokeyring.DeleteAll(keyringService)
	})
	if err != nil {
		return fmt.Errorf("clearing the stored credentials: %w", err)
	}

	if removeErr := os.RemoveAll(s.dir); removeErr != nil {
		return fmt.Errorf("clearing the stored credentials: %w", removeErr)
	}

	return nil
}

// listKey lists key, reporting whether this call wrote the listing.
// The file holds the key, because its name is a digest the key cannot be read back from.
//
// NOTE: A file that does not hold the key lists nothing, so it is written again rather than accepted.
// An interrupted call leaves one behind, and accepting it would hide a secret the keyring goes on to hold.
func (s *keyringStore) listKey(key string) (bool, error) {
	if err := os.MkdirAll(s.dir, credentialsDirMode); err != nil {
		return false, fmt.Errorf("creating the directory for the listed keys: %w", err)
	}

	held, err := os.ReadFile(s.path(key))
	if err == nil && string(held) == key {
		return false, nil
	}

	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("reading the listed key: %w", err)
	}

	// A listing this call could not write is removed, so the next call is not refused by a file listing nothing.
	if err := os.WriteFile(s.path(key), []byte(key), credentialsFileMode); err != nil {
		return false, errors.Join(fmt.Errorf("listing the key: %w", err), s.unlistKey(key))
	}

	return true, nil
}

// loadAll returns every value held, keyed as it was saved.
func (s *keyringStore) loadAll() (map[string]string, error) {
	keys, err := s.storedKeys()
	if err != nil {
		return nil, fmt.Errorf("reading the stored credentials: %w", err)
	}

	records := make(map[string]string, len(keys))

	for _, key := range keys {
		blob, err := s.secret(key)

		// A key naming no secret is indistinguishable from an absent one, so it is passed over.
		if errors.Is(err, errNoSecret) {
			continue
		}

		if err != nil {
			return nil, fmt.Errorf("reading the stored credentials: %w", err)
		}

		records[key] = blob
	}

	return records, nil
}

// path returns the full path to the file listing key.
// The name is a digest of the key, because a key can be longer than a file name component,
// and two keys can differ only in case, which some filesystems treat as one name.
func (s *keyringStore) path(key string) string {
	return filepath.Join(s.dir, fmt.Sprintf("%x", sha256.Sum256([]byte(key))))
}

// save replaces the value held for key, leaving every other key untouched.
func (s *keyringStore) save(key string, blob string) error {
	// The listing goes first, so an interruption cannot leave a secret that nothing lists.
	added, err := s.listKey(key)
	if err != nil {
		return fmt.Errorf("storing the credentials: %w", err)
	}

	err = keyringCall(func() error {
		return gokeyring.Set(keyringService, keyringAccount(key), blob)
	})
	if err == nil {
		return nil
	}

	// Only a listing this call added is rolled back, so a refused write cannot unlist a secret already held.
	//
	// NOTE: A timed-out write outlives this call and may still reach the keyring,
	// so its listing is kept rather than hiding a secret the keyring goes on to hold.
	if added && !errors.Is(err, errKeyringTimeout) {
		err = errors.Join(err, s.unlistKey(key))
	}

	return fmt.Errorf("storing the credentials: %w", err)
}

// secret returns the secret the keyring holds for key.
// A key it holds no secret for is reported as errNoSecret.
func (s *keyringStore) secret(key string) (string, error) {
	var held string

	err := keyringCall(func() error {
		var err error
		held, err = gokeyring.Get(keyringService, keyringAccount(key))

		return err
	})
	if err != nil {
		return "", err
	}

	return held, nil
}

// storedKeys returns the keys that are listed.
func (s *keyringStore) storedKeys() ([]string, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("reading the listed keys: %w", err)
	}

	keys := make([]string, 0, len(entries))

	for _, entry := range entries {
		held, err := os.ReadFile(filepath.Join(s.dir, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("reading the listed keys: %w", err)
		}

		// A file this package did not write lists no key, so it is passed over.
		if len(held) == 0 {
			continue
		}

		keys = append(keys, string(held))
	}

	return keys, nil
}

// unlistKey stops listing key.
func (s *keyringStore) unlistKey(key string) error {
	err := os.Remove(s.path(key))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("unlisting the key: %w", err)
	}

	return nil
}

// keyringAccount returns the account name the keyring holds key under.
//
// The name carries key, so a user browsing the keyring sees the node address.
// It ends in a digest of key, which keeps two keys apart on a backend that compares account names without case.
func keyringAccount(key string) string {
	return fmt.Sprintf("%s#%x", key, sha256.Sum256([]byte(key)))
}

// keyringCall carries out one keyring operation, capped with keyringTimeout.
// A secret the keyring does not hold is reported as errNoSecret.
//
// NOTE: On timeout the operation outlives this call and ends when the keyring finally answers.
// The dependency exposes no cancellable variant, so a hung backend can only be abandoned.
// op must not touch state the caller keeps using.
func keyringCall(op func() error) error {
	// The buffer lets an abandoned operation finish and exit instead of blocking forever on the send.
	answered := make(chan error, 1)

	go func() {
		answered <- op()
	}()

	var err error

	select {
	case err = <-answered:
	case <-time.After(keyringTimeout):
		return errKeyringTimeout
	}

	if errors.Is(err, gokeyring.ErrNotFound) {
		return errNoSecret
	}

	return err
}

// keyringReachable reports whether the OS keyring answers.
//
// Nothing writes the account it reads, so a reachable keyring answers with errNoSecret.
// Any other error, such as a missing D-Bus session or a timeout, counts as unreachable.
func keyringReachable() bool {
	err := keyringCall(func() error {
		_, err := gokeyring.Get(keyringService, keyringProbeAccount)

		return err
	})

	return err == nil || errors.Is(err, errNoSecret)
}
