package credstore

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/zalando/go-keyring"
)

const (
	// keyringAccount is the account identifier paired with keyringService, and holds the first chunk of the value.
	keyringAccount = "default"

	// keyringChunkBytes caps one keyring value, because Windows Credential Manager refuses a larger one.
	// A stored value longer than this is split across keyringAccount and the accounts after it.
	keyringChunkBytes = 2048

	// keyringHealthAccount is the account identifier paired with
	// keyringHealthService.
	keyringHealthAccount = "probe"

	// keyringHealthService is the service identifier of the probe key used
	// to detect whether the keyring backend is reachable. The probe is
	// Get-only, so no entry is ever created in the user's keyring.
	keyringHealthService = "cq-health-probe"

	// keyringService is the service identifier under which cq stores its
	// credential record in the OS keyring.
	keyringService = "cq"

	// keyringTimeout caps a single keyring operation. Some backends can
	// hang in the underlying syscall (notably D-Bus on WSL); the cap
	// surfaces a clear error rather than blocking indefinitely.
	keyringTimeout = 3 * time.Second
)

// errKeyringTimeout is returned when a keyring operation exceeds its timeout.
var errKeyringTimeout = errors.New("credstore: keyring operation timed out")

// Compile-time assertion that *keyringStore satisfies blobStore.
var _ blobStore = (*keyringStore)(nil)

// keyringStore holds the stored value in the OS-native keyring (Keychain on macOS, Secret Service on Linux,
// Credential Manager on Windows).
// Calls are wrapped with keyringTimeout to defend against platform-specific hangs.
//
// NOTE: A value longer than keyringChunkBytes is split across consecutive accounts, because Windows refuses a
// larger one. An interrupted save therefore leaves a value the decoder reads as unreadable, which the caller
// already recovers from by signing in again.
type keyringStore struct{}

// newKeyringStore returns a blobStore backed by the OS keyring.
func newKeyringStore() *keyringStore {
	return &keyringStore{}
}

// delete removes the stored value.
// Returns nil if none is present.
func (s *keyringStore) delete() error {
	return s.deleteFrom(0)
}

// deleteFrom removes the chunk at n and every chunk after it, stopping at the first account holding none.
func (s *keyringStore) deleteFrom(n int) error {
	for ; ; n++ {
		account := keyringChunkAccount(n)

		err := runWithTimeout(keyringTimeout, func() error {
			return keyring.Delete(keyringService, account)
		})
		if errors.Is(err, keyring.ErrNotFound) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("deleting from keyring: %w", err)
		}
	}
}

// load returns the stored value, or an empty string when none is present.
func (s *keyringStore) load() (string, error) {
	var value strings.Builder

	for n := 0; ; n++ {
		account := keyringChunkAccount(n)

		var chunk string

		err := runWithTimeout(keyringTimeout, func() error {
			v, err := keyring.Get(keyringService, account)
			if err != nil {
				return err
			}

			chunk = v

			return nil
		})
		if errors.Is(err, keyring.ErrNotFound) {
			return value.String(), nil
		}

		if err != nil {
			return "", fmt.Errorf("reading from keyring: %w", err)
		}

		value.WriteString(chunk)
	}
}

// save replaces the stored value.
func (s *keyringStore) save(blob string) error {
	written := 0

	for len(blob) > 0 {
		account := keyringChunkAccount(written)
		chunk := blob[:min(len(blob), keyringChunkBytes)]

		if err := runWithTimeout(keyringTimeout, func() error {
			return keyring.Set(keyringService, account, chunk)
		}); err != nil {
			return fmt.Errorf("writing to keyring: %w", err)
		}

		blob = blob[len(chunk):]
		written++
	}

	// A shorter value leaves the chunks beyond it in place, and load would read them as its tail.
	return s.deleteFrom(written)
}

// keyringChunkAccount returns the account holding chunk n, where chunk 0 is keyringAccount.
func keyringChunkAccount(n int) string {
	if n == 0 {
		return keyringAccount
	}

	return keyringAccount + "-" + strconv.Itoa(n)
}

// keyringHealthy reports whether the OS keyring backend appears to be
// reachable. A reachable backend may legitimately have no value at the
// probe key (returning ErrNotFound), so that case counts as healthy. Other
// errors (D-Bus unavailable, timeout, permission denied) indicate the
// backend should not be used.
func keyringHealthy() bool {
	err := runWithTimeout(keyringTimeout, func() error {
		_, err := keyring.Get(keyringHealthService, keyringHealthAccount)

		return err
	})

	return err == nil || errors.Is(err, keyring.ErrNotFound)
}

// runWithTimeout runs op in a goroutine, returning errKeyringTimeout if op
// does not complete within timeout.
//
// On timeout the goroutine outlives this call and exits when op finally
// returns; the buffered result channel guarantees it never blocks on send.
// Repeated calls against a hung backend can't accumulate stuck goroutines
// because keyringHealthy is consulted exactly once at credstore.New, and
// an unhealthy backend routes the rest of the process to the file store.
// zalando/go-keyring exposes no context-aware variant, so a cancellable
// alternative would require forking the dependency.
func runWithTimeout(timeout time.Duration, op func() error) error {
	ch := make(chan error, 1)

	go func() {
		ch <- op()
	}()

	select {
	case err := <-ch:
		return err
	case <-time.After(timeout):
		return errKeyringTimeout
	}
}
