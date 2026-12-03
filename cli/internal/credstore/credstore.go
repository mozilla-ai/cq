package credstore

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/mozilla-ai/cq/sdk/go/node"
)

// errNoNode reports an address that names no node, so it cannot key a set of credentials.
var errNoNode = errors.New("credstore: an address that names no node cannot key credentials")

// Store holds one set of credentials per node.
//
// NOTE: Save and Delete read, modify and write the whole stored value,
// so two processes writing at once can lose the earlier write, including another node's credentials.
// The CLI uses one instance per command invocation.
type Store interface {
	// Delete removes the credentials held for addr and reports whether any stored value was cleared.
	Delete(addr node.Addr) (bool, error)

	// Load returns the credentials held, keyed by node.
	Load() (Sessions, error)

	// Save replaces the credentials held for addr.
	Save(addr node.Addr, creds Credentials) error
}

// Credentials is the persisted session state for a logged-in user.
type Credentials struct {
	// SessionJWT is the OIDC session token issued by the platform. Required.
	SessionJWT string `json:"session_jwt"`

	// SessionExpiresAt is the JWT expiry as reported by the server. Zero
	// when the server did not include an expiry; treated as "unknown".
	SessionExpiresAt time.Time `json:"session_expires_at,omitzero"`

	// Username is the platform-side username at the time of last login,
	// cached so "cq auth status" can render identity without a network call.
	Username string `json:"username"`
}

// Sessions is the credentials held, keyed by the node that issued them.
// The zero value holds none and reads like any other empty map.
type Sessions map[node.Addr]Credentials

// New returns a Store backed by the OS keyring when reachable, falling
// back to a chmod-600 file under fileDir when it is not (for example,
// headless Linux without a running D-Bus session). The caller is
// responsible for resolving fileDir from whatever configuration source
// it owns; credstore deals only with storage.
//
// Selection happens once at construction time. The returned Store does
// not silently switch backends mid-process if keyring availability
// changes.
func New(fileDir string) (Store, error) {
	if keyringHealthy() {
		return &keyedStore{blobs: newKeyringStore()}, nil
	}

	blobs, err := newFileStore(fileDir)
	if err != nil {
		return nil, err
	}

	return &keyedStore{blobs: blobs}, nil
}

// Nodes returns every node holding credentials, A-Z.
func (s Sessions) Nodes() node.Addrs {
	return slices.SortedFunc(maps.Keys(s), func(left node.Addr, right node.Addr) int {
		return cmp.Compare(left.String(), right.String())
	})
}
