package credstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	// credentialsDirMode is the POSIX mode used when creating a storage
	// directory. Has no effect on Windows, which relies on the inherited
	// per-user ACL.
	credentialsDirMode os.FileMode = 0o700

	// credentialsFileMode is the POSIX mode applied to a stored file.
	// Same Windows caveat as credentialsDirMode.
	credentialsFileMode os.FileMode = 0o600

	// credentialsFilename is the name of the JSON file written under the
	// configured directory.
	credentialsFilename = "credentials"

	// jsonIndentSpaces is the number of spaces used per indent level when
	// serialising the on-disk credentials JSON.
	jsonIndentSpaces = 2
)

// jsonIndent is the indent string used by encoding/json when writing the
// credentials file. Derived from jsonIndentSpaces so the count and string
// can never drift apart.
var jsonIndent = strings.Repeat(" ", jsonIndentSpaces)

// Compile-time assertion that *fileStore satisfies blobStore.
var _ blobStore = (*fileStore)(nil)

// fileStore holds the stored value as a JSON file inside dir.
//
// On POSIX systems the file is written with mode 0600 and the directory is created with mode 0700 so the credentials
// are readable only by the owning user.
// Windows applies its inherited per-user ACL instead;
// the permission bits passed to the standard library are advisory there.
//
// fileStore is the fallback used when the OS keyring is unreachable (typically headless Linux without D-Bus).
// It is not as resistant to same-user processes as the keyring backend; see package documentation.
type fileStore struct {
	dir string
}

// newFileStore returns a fileStore writing to dir.
// The directory is not created until a value is saved. dir must be non-empty.
func newFileStore(dir string) (*fileStore, error) {
	if dir == "" {
		return nil, errors.New("the directory for the stored credentials must not be empty")
	}

	return &fileStore{dir: dir}, nil
}

// delete removes the value held for key and reports whether one was held.
func (s *fileStore) delete(key string) (bool, error) {
	records, err := s.loadAll()
	if err != nil {
		return false, err
	}

	if _, held := records[key]; !held {
		return false, nil
	}

	delete(records, key)

	if len(records) == 0 {
		return true, s.deleteAll()
	}

	return true, s.write(records)
}

// deleteAll removes the stored file.
// Returns nil if it does not exist.
func (s *fileStore) deleteAll() error {
	err := os.Remove(s.path())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing credentials file: %w", err)
	}

	return nil
}

// loadAll returns every value held, keyed as it was saved.
func (s *fileStore) loadAll() (map[string]string, error) {
	raw, err := os.ReadFile(s.path())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}

		return nil, fmt.Errorf("reading credentials file: %w", err)
	}

	var stored map[string]json.RawMessage
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, ErrUnreadable
	}

	records := make(map[string]string, len(stored))
	for key, blob := range stored {
		records[key] = string(blob)
	}

	return records, nil
}

// path returns the full path to the credentials file.
func (s *fileStore) path() string {
	return filepath.Join(s.dir, credentialsFilename)
}

// save replaces the value held for key, leaving every other key untouched.
func (s *fileStore) save(key string, blob string) error {
	records, err := s.loadAll()
	if err != nil && !errors.Is(err, ErrUnreadable) {
		return err
	}

	if records == nil {
		records = make(map[string]string, 1)
	}

	records[key] = blob

	return s.write(records)
}

// write replaces the stored file with records,
// ensuring the directory exists with credentialsDirMode and the file is written with credentialsFileMode.
//
// NOTE: each value is written as the JSON it already is, so the file reads as one document rather than
// quoted text. A value that is not JSON fails to encode rather than being stored unreadably.
func (s *fileStore) write(records map[string]string) error {
	stored := make(map[string]json.RawMessage, len(records))
	for key, blob := range records {
		if !json.Valid([]byte(blob)) {
			return fmt.Errorf("encoding credentials for %s: the value is not JSON", key)
		}

		stored[key] = json.RawMessage(blob)
	}

	body, err := json.MarshalIndent(stored, "", jsonIndent)
	if err != nil {
		return fmt.Errorf("encoding credentials: %w", err)
	}

	if err := os.MkdirAll(s.dir, credentialsDirMode); err != nil {
		return fmt.Errorf("creating credentials directory: %w", err)
	}

	if err := s.writeAtomic(body); err != nil {
		return fmt.Errorf("writing credentials file: %w", err)
	}

	return nil
}

// writeAtomic writes data to a temporary file in the same directory and
// renames it over the credentials file. The temporary file is created with
// credentialsFileMode so the final file never exists at broader permissions,
// even transiently. On any error the temporary file is removed.
func (s *fileStore) writeAtomic(data []byte) (rerr error) {
	final := s.path()

	tmp, err := os.CreateTemp(filepath.Dir(final), filepath.Base(final)+".tmp-*")
	if err != nil {
		return err
	}

	tmpName := tmp.Name()

	defer func() {
		if rerr != nil {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(credentialsFileMode); err != nil {
		_ = tmp.Close()

		return err
	}

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()

		return err
	}

	if err := tmp.Close(); err != nil {
		return err
	}

	return os.Rename(tmpName, final)
}
