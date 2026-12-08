package auth

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/mozilla-ai/cq/sdk/go/node"

	"github.com/mozilla-ai/cq/cli/internal/credstore"
)

// LogoutConfig gathers the inputs to Logout.
type LogoutConfig struct {
	// Store is the credstore to clear.
	Store credstore.Store

	// Node is the node whose credentials are cleared.
	Node node.Addr

	// Client is the platform HTTP client. Required only when Revoke is
	// true.
	Client Client

	// Revoke asks the platform to invalidate the current session before
	// local credentials are deleted.
	Revoke bool

	// AllDevices requests server-side revocation across every device.
	// Ignored unless Revoke is true.
	AllDevices bool

	// Out receives the user-facing acknowledgement. Defaults to
	// io.Discard when nil.
	Out io.Writer
}

// Logout clears the session credentials held for Node.
//
// When Revoke is true, Logout first asks the platform to invalidate the session, then clears local credentials.
// Non-401 revocation failures leave local credentials untouched so the user can retry.
func Logout(ctx context.Context, p LogoutConfig) error {
	out := p.Out
	if out == nil {
		out = io.Discard
	}

	// The two outcomes are reported separately,
	// because one sentence covering both would have to drop whichever it did not mention.
	// A revocation the user asked for is never swallowed by an absent local record.
	clearAndReport := func(server string) error {
		cleared, err := p.Store.Delete(p.Node)
		if err != nil {
			return fmt.Errorf("clearing credentials: %w", err)
		}

		local := "local credentials cleared"
		if !cleared {
			local = "local credentials already absent"
		}

		if server == "" {
			_, _ = fmt.Fprintf(out, "Signed out (%s).\n", local)

			return nil
		}

		_, _ = fmt.Fprintf(out, "Signed out (%s; %s).\n", server, local)

		return nil
	}

	if !p.Revoke {
		return clearAndReport("")
	}

	sessions, err := p.Store.Load()
	if err != nil {
		return fmt.Errorf("loading credentials: %w", err)
	}

	creds, ok := sessions[p.Node]
	if !ok || creds.SessionJWT == "" {
		// No token could be read, so none could be presented for revocation.
		// Anything stored is still cleared rather than left behind.
		return clearAndReport("no readable session to revoke")
	}

	if p.Client == nil {
		return errors.New("auth: Logout with Revoke requires Client")
	}

	if err := p.Client.Logout(ctx, creds.SessionJWT, p.AllDevices); err != nil {
		if errors.Is(err, ErrSessionExpired) {
			return clearAndReport("server revocation unconfirmed, the session was already invalid")
		}

		return fmt.Errorf("revoking server session: %w", err)
	}

	if p.AllDevices {
		return clearAndReport("server session revoked on all devices")
	}

	return clearAndReport("server session revoked")
}
