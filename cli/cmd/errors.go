package cmd

import (
	"errors"
	"fmt"

	"github.com/mozilla-ai/cq/sdk/go/env"
)

// errNoNodeConfigured reports that no node was named, with the one wording every command that needs one uses.
var errNoNodeConfigured = fmt.Errorf("no node address configured. Set %s or pass --addr", env.Addr)

// errNotSignedIn reports that no node holds credentials, which naming an address does not change.
var errNotSignedIn = errors.New(`not signed in to any node. Run "cq auth login <provider>" first`)
