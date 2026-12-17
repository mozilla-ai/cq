package auth

import (
	"fmt"
	"io"
	"time"

	"github.com/mozilla-ai/cq/cli/internal/credstore"
)

// Status reports the sign-in state of each node in Nodes.
// It returns ErrNotSignedIn when none of them holds credentials,
// so the cobra layer can exit non-zero for shell scripts that gate on sign-in.
func Status(w io.Writer, ncs []credstore.NodeCredential) error {
	if w == nil {
		w = io.Discard
	}

	if len(ncs) == 0 {
		_, _ = fmt.Fprintln(w, `Not signed in. Run "cq auth login <provider>" to sign in.`)

		return ErrNotSignedIn
	}

	for i, nc := range ncs {
		if i > 0 {
			_, _ = fmt.Fprintln(w)
		}

		_, _ = fmt.Fprintf(w, "Server:    %s\n", nc.Addr)
		_, _ = fmt.Fprintf(w, "Signed in: %s\n", nc.Credential.Username)

		if !nc.Credential.SessionExpiresAt.IsZero() {
			_, _ = fmt.Fprintf(w, "Expires:   %s\n", nc.Credential.SessionExpiresAt.Format(time.RFC3339))
		}
	}

	return nil
}
