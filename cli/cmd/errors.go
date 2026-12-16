package cmd

import (
	"errors"
	"fmt"

	"github.com/mozilla-ai/cq/sdk/go/env"
	"github.com/mozilla-ai/cq/sdk/go/node"
)

// errCredentialsUnreadable reports credentials no command can use,
// with the one wording every command that loads them uses.
var errCredentialsUnreadable = errors.New(
	`the stored credentials are not in a layout this release reads. ` +
		`Run "cq auth logout --all-nodes" to clear them, then sign in again`,
)

// errNoNodeConfigured reports that no node was named, with the one wording every command that needs one uses.
var errNoNodeConfigured = fmt.Errorf("no node address configured. Set %s or pass --addr", env.Addr)

// errNotSignedIn reports that no node holds credentials, which naming an address does not change.
var errNotSignedIn = errors.New(`not signed in to any node. Run "cq auth login <provider>" first`)

// newErrAmbiguousNode reports that several nodes hold credentials and none was named,
// with the one wording every command that acts on a single node uses.
func newErrAmbiguousNode(addrs node.Addrs) error {
	return fmt.Errorf(
		"credentials are held for several nodes, so name one with --addr or %s. Signed in to: %s",
		env.Addr,
		addrs,
	)
}
