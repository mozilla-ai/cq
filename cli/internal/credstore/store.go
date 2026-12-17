package credstore

import (
	"encoding/json"
	"fmt"

	"github.com/mozilla-ai/cq/sdk/go/node"
)

// Compile-time assertion that *keyedStore satisfies Store.
var _ Store = (*keyedStore)(nil)

// blobStore holds one JSON value per key.
//
// A value is returned as the same JSON it was saved as, though not necessarily as the same bytes,
// because a backend may store it in a form that reads well where it lives.
//
// NOTE: A backend may hold a value this release cannot read, which loadAll reports as ErrUnreadable.
// Only deleteAll is guaranteed to remove such a value, because no key names it.
type blobStore interface {
	// delete removes the value held for key and reports whether one was held.
	delete(key string) (bool, error)

	// deleteAll removes every value held, including one no key names.
	deleteAll() error

	// loadAll returns every value held, keyed as it was saved.
	loadAll() (map[string]string, error)

	// save replaces the value held for key, leaving every other key untouched.
	// A blob that is not JSON is refused.
	save(key string, blob string) error
}

// keyedStore holds each credential against the node that issued it.
//
// One node's credential is one value under that node's address, so saving one node cannot disturb another.
// A value that does not read as a credential makes the whole store unreadable, because what else it holds is unknown.
// A backend that failed to answer says nothing about what is stored, so it always propagates.
//
// NOTE: Delete reaches a value only by the address it is held under,
// so DeleteAll is the only call that removes one held under anything else.
type keyedStore struct {
	blobs blobStore
}

// Delete removes the credential held for addr and reports whether any stored value was cleared.
func (s *keyedStore) Delete(addr node.Addr) (bool, error) {
	if !addr.IsValid() {
		return false, errNoNode
	}

	return s.blobs.delete(addr.String())
}

// DeleteAll removes every set of credentials held, including a value no address names.
//
// NOTE: It clears a store whose contents this release cannot read, because it does not read them.
func (s *keyedStore) DeleteAll() error {
	return s.blobs.deleteAll()
}

// Load returns every credential held.
func (s *keyedStore) Load() (*NodeCredentials, error) {
	return s.read()
}

// Save replaces the credential held for the node nc names, and drops every stored key that names no node.
//
// NOTE: A credential must carry a session token, because that token is the whole proof of the sign-in.
// A key naming no node makes the whole store unreadable, so keeping it would leave this save
// reporting success over a store no later read can use.
func (s *keyedStore) Save(nc NodeCredential) error {
	if !nc.Addr.IsValid() {
		return errNoNode
	}

	if nc.Credential.SessionJWT == "" {
		return errNoSessionToken
	}

	body, err := json.MarshalIndent(nc.Credential, "", jsonIndent)
	if err != nil {
		return fmt.Errorf("encoding credentials: %w", err)
	}

	if err := s.deleteNodelessKeys(); err != nil {
		return err
	}

	return s.blobs.save(nc.Addr.String(), string(body))
}

// deleteNodelessKeys removes every stored key that does not read as a node address.
func (s *keyedStore) deleteNodelessKeys() error {
	records, err := s.blobs.loadAll()
	if err != nil {
		return err
	}

	for key := range records {
		if _, err := node.ParseAddr(key); err == nil {
			continue
		}

		if _, err := s.blobs.delete(key); err != nil {
			return fmt.Errorf("clearing a stored key naming no node: %w", err)
		}
	}

	return nil
}

// read returns the credentials held, reporting ErrUnreadable when any stored value does not read as one.
func (s *keyedStore) read() (*NodeCredentials, error) {
	records, err := s.blobs.loadAll()
	if err != nil {
		return nil, err
	}

	ncs := &NodeCredentials{
		creds: make(map[node.Addr]Credential, len(records)),
	}

	for key, blob := range records {
		addr, err := node.ParseAddr(key)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid node address", ErrUnreadable)
		}

		var cred Credential
		if err := json.Unmarshal([]byte(blob), &cred); err != nil {
			return nil, fmt.Errorf("%w: invalid credential", ErrUnreadable)
		}

		if cred.SessionJWT == "" {
			return nil, fmt.Errorf("%w: no session token", ErrUnreadable)
		}

		ncs.creds[addr] = cred
	}

	return ncs, nil
}
