package credstore

import "sync"

// inMemoryStore holds the stored value in memory.
type inMemoryStore struct {
	mu   sync.Mutex
	blob string
}

// NewInMemoryStore returns a Store holding its credentials in memory, for callers that must not touch the keyring or the disk.
func NewInMemoryStore() Store {
	return &keyedStore{blobs: &inMemoryStore{}}
}

// delete removes the stored value.
func (m *inMemoryStore) delete() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.blob = ""

	return nil
}

// load returns the stored value, or an empty string when none is present.
func (m *inMemoryStore) load() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.blob, nil
}

// save replaces the stored value.
func (m *inMemoryStore) save(blob string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.blob = blob

	return nil
}
