package auth

import (
	"fmt"
	"io"
	"time"

	"github.com/mozilla-ai/cq/sdk/go/node"

	"github.com/mozilla-ai/cq/cli/internal/credstore"
)

// StatusConfig gathers the inputs to Status.
type StatusConfig struct {
	// Sessions are the credentials to report from.
	Sessions credstore.Sessions

	// Nodes are the nodes to report on, in the order given.
	Nodes node.Addrs

	// Out receives the rendered status output. Defaults to io.Discard
	// when nil.
	Out io.Writer
}

// Status reports the sign-in state of each node in Nodes.
// It returns ErrNotSignedIn when none of them holds credentials,
// so the cobra layer can exit non-zero for shell scripts that gate on sign-in.
//
// Status reads neither the store nor the platform, so what it reports is whatever the caller loaded.
// The session's actual validity is observed when the user runs a control-plane command.
func Status(p StatusConfig) error {
	out := p.Out
	if out == nil {
		out = io.Discard
	}

	reported := 0

	for _, addr := range p.Nodes {
		creds, ok := p.Sessions[addr]
		if !ok {
			continue
		}

		if reported > 0 {
			_, _ = fmt.Fprintln(out)
		}

		reportNode(out, addr, creds)

		reported++
	}

	if reported == 0 {
		_, _ = fmt.Fprintln(out, `Not signed in. Run "cq auth login <provider>" to sign in.`)

		return ErrNotSignedIn
	}

	return nil
}

// reportNode writes the sign-in state held for one node.
func reportNode(out io.Writer, addr node.Addr, creds credstore.Credentials) {
	_, _ = fmt.Fprintf(out, "Server:    %s\n", addr)
	_, _ = fmt.Fprintf(out, "Signed in: %s\n", creds.Username)

	if !creds.SessionExpiresAt.IsZero() {
		_, _ = fmt.Fprintf(out, "Expires:   %s\n", creds.SessionExpiresAt.Format(time.RFC3339))
	}
}
