package credstore

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/mozilla-ai/cq/sdk/go/node"
)

// ErrUnreadable reports a stored value that is not in a layout this release reads.
var ErrUnreadable = errors.New("the stored value is not in a layout this release reads")

// errNoNode reports an address that names no node, so it cannot key a credential.
var errNoNode = errors.New("an address that names no node cannot key credentials")

// errNoSessionToken reports a credential holding no session token, which is no proof of a sign-in.
var errNoSessionToken = errors.New("a credential without a session token cannot be stored")

// Store holds one credential per node.
//
// NOTE: Save writes one node's credential and leaves every other node's alone.
// Two processes saving at once can still lose one of the two,
// because each backend rewrites a shared record of the nodes it holds.
// The CLI uses one instance per command invocation.
type Store interface {
	// Delete removes the credential held for addr and reports whether any stored value was cleared.
	Delete(addr node.Addr) (bool, error)

	// DeleteAll removes every credential held, including a value no address names.
	//
	// NOTE: An implementation must clear a store it cannot read, so it must not read what is held.
	DeleteAll() error

	// Load returns all stored credentials.
	//
	// NOTE: It returns no credentials and reports ErrUnreadable if any stored value cannot be read.
	Load() (*NodeCredentials, error)

	// Save replaces the credential held for the node nc names.
	//
	// NOTE: A credential must carry a session token. An implementation refuses one that does not.
	Save(nc NodeCredential) error
}

// Credential is the stored proof of one sign-in.
type Credential struct {
	// SessionJWT is the OIDC session token issued by the platform. Required.
	SessionJWT string `json:"session_jwt"`

	// SessionExpiresAt is the JWT expiry as reported by the server. Zero
	// when the server did not include an expiry; treated as "unknown".
	SessionExpiresAt time.Time `json:"session_expires_at,omitzero"`

	// Username is the platform-side username at the time of last login,
	// cached so "cq auth status" can render identity without a network call.
	Username string `json:"username"`
}

// NodeCredential represents a credential and the node address it applies to.
type NodeCredential struct {
	Addr       node.Addr
	Credential Credential
}

// NodeCredentials is the credentials held, keyed by the node address that issued them.
// The zero value holds none and reads like any other empty map.
type NodeCredentials struct {
	creds map[node.Addr]Credential
}

// New returns a Store backed by the OS keyring when reachable, falling back to a file under fileDir that only the
// current user can read when it is not (for example, headless Linux without a running D-Bus session).
//
// Both backends write under fileDir, so it must not be empty.
//
// The caller is responsible for resolving fileDir from whatever configuration source it owns;
// credstore deals only with storage.
//
// Selection happens once at construction time. The returned Store does not silently switch backends mid-process
// if keyring availability changes.
func New(fileDir string) (Store, error) {
	if !keyringReachable() {
		blobs, err := newFileStore(fileDir)
		if err != nil {
			return nil, err
		}
		return &keyedStore{blobs: blobs}, nil
	}

	blobs, err := newKeyringStore(fileDir)
	if err != nil {
		return nil, err
	}

	return &keyedStore{blobs: blobs}, nil
}

// Addrs returns every credential holding node in lexicographic address order.
func (nc *NodeCredentials) Addrs() node.Addrs {
	return slices.SortedFunc(maps.Keys(nc.creds), func(left node.Addr, right node.Addr) int {
		return cmp.Compare(left.String(), right.String())
	})
}

// All returns every node credential in lexicographic address order.
func (nc *NodeCredentials) All() []NodeCredential {
	addrs := nc.Addrs()

	result := make([]NodeCredential, 0, len(addrs))
	for _, addr := range addrs {
		result = append(result, NodeCredential{
			Addr:       addr,
			Credential: nc.creds[addr],
		})
	}

	return result
}

func (nc *NodeCredentials) ByAddr(addr node.Addr) (Credential, bool) {
	res, ok := nc.creds[addr]
	if !ok {
		return Credential{}, false
	}

	return res, true
}
