package auth

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/mozilla-ai/cq/sdk/go/node"

	"github.com/mozilla-ai/cq/cli/internal/credstore"
)

const (
	// ServerRevokeNone asks the server for no revocation, so only local credentials are cleared.
	ServerRevokeNone ServerRevocation = iota

	// ServerRevokeSession asks the server to invalidate the session for this device.
	ServerRevokeSession

	// ServerRevokeAllDevices asks the server to invalidate the session on every device.
	ServerRevokeAllDevices
)

// ServerRevocation states what a sign-out asks the server to invalidate.
type ServerRevocation int

// LogoutConfig gathers the inputs to Logout.
type LogoutConfig struct {
	// Store holds the credentials to clear.
	Store credstore.Store

	// ClientFor builds the platform client for one node.
	// Required for every ServerRevocation but ServerRevokeNone.
	ClientFor func(addr node.Addr) Client

	// ServerRevocation is what the server is asked to invalidate before local credentials are deleted.
	ServerRevocation ServerRevocation

	// AllNodes clears every node the store holds, including any value no address names.
	AllNodes bool
}

// Logout clears the credentials held for addr, or for every node when cfg.AllNodes is set.
// Setting cfg.AllNodes ignores addr, so clearing every node needs no caller to drop the address first.
//
// For every ServerRevocation but ServerRevokeNone, each node is asked to invalidate its session first.
// A node that refuses keeps its credentials, so the sign-out can be retried.
//
// NOTE: A zero addr names no node, so the only node that holds credentials is cleared.
// ErrNotSignedIn reports that none holds any, and AmbiguousNodeError reports that several do.
func Logout(ctx context.Context, w io.Writer, cfg LogoutConfig, addr node.Addr) error {
	if w == nil {
		w = io.Discard
	}

	// Return early if server-side revocation is not required, and we're logging out of all nodes.
	// Nothing has to be read to clear everything, which is the only route to a store that cannot be read.
	if cfg.ServerRevocation == ServerRevokeNone && cfg.AllNodes {
		if err := cfg.Store.DeleteAll(); err != nil {
			return fmt.Errorf("deleting all credentials: %w", err)
		}

		_, _ = fmt.Fprintln(w, "Signed out: local credentials removed for all nodes")

		return nil
	}

	// Select the node credentials to operate on.
	ncs, err := selectNodeCredentials(cfg, addr)
	if err != nil {
		return err
	}

	var errs []error

	revoked, err := revokeNodeCredentials(ctx, w, cfg, ncs)
	if err != nil {
		errs = append(errs, fmt.Errorf("revocation: %w", err))
	}

	// Delete everything only when every node was revoked, so a node that refused keeps its credential.
	if cfg.AllNodes && len(revoked) == len(ncs) {
		if err := cfg.Store.DeleteAll(); err != nil {
			return fmt.Errorf("deleting all credentials: %w", err)
		}

		_, _ = fmt.Fprintln(w, "Signed out: local credentials removed for all nodes")

		return nil
	}

	// Delete each remaining locally stored cred.
	for _, n := range revoked {
		local, err := cfg.Store.Delete(n.Addr)
		if err != nil {
			errs = append(errs, fmt.Errorf("clearing credentials (%s): %w", n.Addr, err))

			continue
		}

		_, _ = fmt.Fprintf(w, "Signed out (%s): removed local credentials: %t\n", n.Addr, local)
	}

	return errors.Join(errs...)
}

// revokeNodeCredentials asks each node to invalidate its session and returns those that are safe to clear.
//
// NOTE: A node reporting ErrSessionExpired holds no session left to revoke, so it counts as revoked.
func revokeNodeCredentials(
	ctx context.Context,
	w io.Writer,
	cfg LogoutConfig,
	ncs []credstore.NodeCredential,
) ([]credstore.NodeCredential, error) {
	if cfg.ServerRevocation == ServerRevokeNone {
		return ncs, nil // Nothing to revoke.
	}

	var (
		errs    []error
		revoked []credstore.NodeCredential
	)

	revokeAllDevices := cfg.ServerRevocation == ServerRevokeAllDevices

	for _, n := range ncs {
		if err := ctx.Err(); err != nil {
			return revoked, err
		}

		client := cfg.ClientFor(n.Addr)
		err := client.Logout(ctx, n.Credential.SessionJWT, revokeAllDevices)
		if err != nil && !errors.Is(err, ErrSessionExpired) {
			errs = append(errs, fmt.Errorf("logout (%s): %w", n.Addr, err))
			continue
		}

		_, _ = fmt.Fprintf(w, "Revoked server session (%s): all devices: %t\n", n.Addr, revokeAllDevices)

		revoked = append(revoked, n)
	}

	return revoked, errors.Join(errs...)
}

// selectNodeCredentials returns the node credentials a sign-out acts on.
func selectNodeCredentials(cfg LogoutConfig, addr node.Addr) ([]credstore.NodeCredential, error) {
	creds, err := cfg.Store.Load()
	if err != nil {
		return nil, fmt.Errorf("loading credentials: %w", err)
	}

	if cfg.AllNodes {
		return creds.All(), nil
	}

	if addr.IsValid() {
		c, ok := creds.ByAddr(addr)
		if !ok {
			return nil, fmt.Errorf("credential not found for requested address: %s", addr)
		}

		return []credstore.NodeCredential{{Addr: addr, Credential: c}}, nil
	}

	addrs := creds.Addrs()

	switch len(addrs) {
	case 0:
		return nil, ErrNotSignedIn
	case 1:
		return creds.All(), nil
	default:
		return nil, &AmbiguousNodeError{Addrs: addrs}
	}
}
