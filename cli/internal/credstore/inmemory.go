package credstore

import (
	"maps"
	"sync"
)

// Compile-time assertion that *inMemoryStore satisfies blobStore.
var _ blobStore = (*inMemoryStore)(nil)

// inMemoryStore holds one value per key in memory.
type inMemoryStore struct {
	mu      sync.Mutex
	records map[string]string
}

// NewInMemoryStore returns a Store holding its credentials in memory, for callers that must not touch the keyring or the disk.
func NewInMemoryStore() Store {
	return &keyedStore{blobs: &inMemoryStore{}}
}

// delete removes the value held for key and reports whether one was held.
func (m *inMemoryStore) delete(key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, held := m.records[key]; !held {
		return false, nil
	}

	delete(m.records, key)

	return true, nil
}

// deleteAll removes every value held.
func (m *inMemoryStore) deleteAll() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.records = nil

	return nil
}

// loadAll returns every value held, keyed as it was saved.
func (m *inMemoryStore) loadAll() (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.records == nil {
		return nil, nil
	}

	return maps.Clone(m.records), nil
}

// save replaces the value held for key, leaving every other key untouched.
func (m *inMemoryStore) save(key string, blob string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.records == nil {
		m.records = make(map[string]string, 1)
	}

	m.records[key] = blob

	return nil
}
