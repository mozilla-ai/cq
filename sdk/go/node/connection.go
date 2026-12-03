package node

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"

	"github.com/mozilla-ai/cq/sdk/go/env"
)

// maxRedirects caps a redirect chain, as Go's own default policy does.
const maxRedirects = 10

// ConnectionOption configures a ConnectionPolicy.
type ConnectionOption func(*connectionConfig) error

// ConnectionPolicy decides whether a request may cross a connection.
//
// The zero value refuses plain HTTP to every host on the network, so a caller that builds no policy fails closed.
// Plain http to a loopback host needs no opt-in, because that request reaches no network.
type ConnectionPolicy struct {
	// insecure permits a request to cross plain HTTP to a host on the network, which sends it in clear text.
	insecure bool
}

// NewConnectionPolicy creates a ConnectionPolicy from opts.
// An option not supplied takes its default, which each With function documents.
func NewConnectionPolicy(opts ...ConnectionOption) (ConnectionPolicy, error) {
	var cfg connectionConfig

	for _, opt := range opts {
		if err := opt(&cfg); err != nil {
			return ConnectionPolicy{}, err
		}
	}

	// Read even when an option supplied the value, so an unreadable variable is reported rather than ignored.
	fromEnv, err := insecureConnectionFromEnv()
	if err != nil {
		return ConnectionPolicy{}, err
	}

	if cfg.insecure != nil {
		return ConnectionPolicy{insecure: *cfg.insecure}, nil
	}

	return ConnectionPolicy{insecure: fromEnv}, nil
}

// WithInsecureConnection sets whether a request may cross plain HTTP to a host on the network,
// which sends it in clear text.
//
// The default is CQ_INSECURE_CONNECTION, or false when that variable is unset or empty.
func WithInsecureConnection(allowed bool) ConnectionOption {
	return func(c *connectionConfig) error {
		c.insecure = &allowed

		return nil
	}
}

// connectionConfig holds the values the options set, before their defaults are applied.
type connectionConfig struct {
	// insecure is the value WithInsecureConnection set, or nil when it was not supplied.
	insecure *bool
}

// CheckAddr returns an error when a credential may not cross a connection to addr.
func (p ConnectionPolicy) CheckAddr(addr Addr) error {
	if addr.IsHTTPS() || addr.IsLoopback() || (p.insecure && addr.IsValid()) {
		return nil
	}

	return fmt.Errorf(
		"%w to %s. Use https, or set %s=true to allow it",
		ErrInsecureConnection,
		addr,
		env.InsecureConnection,
	)
}

// CheckRedirect returns the net/http CheckRedirect function that refuses a hop a request may not cross.
//
// NOTE: Go's own policy copies the Authorization header to any host matching the first one,
// comparing hostnames and not schemes, so an https to http redirect would otherwise carry a credential in clear text.
func (p ConnectionPolicy) CheckRedirect() func(req *http.Request, via []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}

		if req.URL == nil {
			return fmt.Errorf("%w: the destination is not a usable address", ErrInsecureConnection)
		}

		return p.CheckURL(req.URL.String())
	}
}

// CheckURL returns an error when a credential may not cross a connection to rawURL.
//
// Only the scheme and the host decide it, because a destination carries a path, a query and credentials that a node
// address may not, and none of those change the network the request crosses.
//
// NOTE: A destination this package cannot read is one it cannot judge, so it is refused.
func (p ConnectionPolicy) CheckURL(rawURL string) error {
	unusable := func(err error) error {
		return fmt.Errorf("%w: the destination is not a usable address: %w", ErrInsecureConnection, err)
	}

	trimmed, err := usableCharacters(rawURL)
	if err != nil {
		return unusable(err)
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return unusable(err)
	}

	addr, err := addrFromURL(parsed)
	if err != nil {
		return unusable(err)
	}

	return p.CheckAddr(addr)
}

// insecureConnectionFromEnv reads the plain-HTTP opt-in from the environment.
//
// NOTE: An unset or empty variable is not an opt-in, so only a value that states neither true nor
// false is an error.
func insecureConnectionFromEnv() (bool, error) {
	value := os.Getenv(env.InsecureConnection)
	if value == "" {
		return false, nil
	}

	allowed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s must be true or false when present, not %q", env.InsecureConnection, value)
	}

	return allowed, nil
}
