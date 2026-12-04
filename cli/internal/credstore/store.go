package credstore

import (
	"encoding/json"
	"fmt"

	"github.com/mozilla-ai/cq/sdk/go/node"
)

// Compile-time assertion that *keyedStore satisfies Store.
var _ Store = (*keyedStore)(nil)

// blobStore holds the whole stored value as one opaque string.
type blobStore interface {
	// delete removes the stored value, returning nil when none exists.
	delete() error

	// load returns the stored value, or an empty string when none exists.
	load() (string, error)

	// save replaces the stored value.
	save(blob string) error
}

// keyedStore holds each set of credentials against the node that issued it.
//
// The stored value has one shape.
// A value that cannot be read as that shape holds credentials this release cannot name, so Load reports none,
// Save replaces it, and Delete clears it.
// A backend that failed to answer says nothing about what is stored, so it always propagates.
//
// NOTE: An unreadable value is replaced rather than reported, so a caller cannot tell it from an absent one.
// That costs a diagnostic and is accepted,
// because the recovery is one sign-in and reporting it would reintroduce a condition every caller has to handle.
type keyedStore struct {
	blobs blobStore
}

// Delete removes the credentials held for addr and reports whether any stored value was cleared.
func (s *keyedStore) Delete(addr node.Addr) (bool, error) {
	if !addr.IsValid() {
		return false, errNoNode
	}

	sessions, unreadable, err := s.read()
	if err != nil {
		return false, err
	}

	if unreadable {
		return true, s.blobs.delete()
	}

	if _, held := sessions[addr]; !held {
		return false, nil
	}

	delete(sessions, addr)

	if len(sessions) == 0 {
		return true, s.blobs.delete()
	}

	return true, s.write(sessions)
}

// Load returns the credentials held, keyed by node.
func (s *keyedStore) Load() (Sessions, error) {
	sessions, _, err := s.read()

	return sessions, err
}

// Save replaces the credentials held for addr.
func (s *keyedStore) Save(addr node.Addr, creds Credentials) error {
	if !addr.IsValid() {
		return errNoNode
	}

	sessions, _, err := s.read()
	if err != nil {
		// Overwriting after a failed read would discard the other nodes.
		return err
	}

	if sessions == nil {
		sessions = make(Sessions, 1)
	}

	sessions[addr] = creds

	return s.write(sessions)
}

// read returns the credentials held,
// and whether a stored value exists that this release cannot read as credentials keyed by node.
func (s *keyedStore) read() (Sessions, bool, error) {
	blob, err := s.blobs.load()
	if err != nil {
		return nil, false, err
	}

	if blob == "" {
		return nil, false, nil
	}

	sessions, err := decodeSessions(blob)
	if err != nil {
		return nil, true, nil
	}

	return sessions, false, nil
}

// write replaces the stored value with sessions.
func (s *keyedStore) write(sessions Sessions) error {
	stored := make(map[string]Credentials, len(sessions))
	for addr, creds := range sessions {
		stored[addr.String()] = creds
	}

	body, err := json.MarshalIndent(stored, "", jsonIndent)
	if err != nil {
		return fmt.Errorf("encoding credentials: %w", err)
	}

	return s.blobs.save(string(body))
}

// decodeSessions returns the sessions blob holds, or an error when blob does not hold credentials keyed by node.
func decodeSessions(blob string) (Sessions, error) {
	var stored map[string]Credentials
	if err := json.Unmarshal([]byte(blob), &stored); err != nil {
		return nil, fmt.Errorf("decoding credentials: %w", err)
	}

	sessions := make(Sessions, len(stored))

	for key, creds := range stored {
		addr, err := node.ParseAddr(key)
		if err != nil {
			return nil, fmt.Errorf("credentials are not keyed by node: %w", err)
		}

		sessions[addr] = creds
	}

	return sessions, nil
}
