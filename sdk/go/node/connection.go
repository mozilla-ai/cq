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
//
// NOTE: The fields it sets are unexported, so only this package can define one.
type ConnectionOption func(*ConnectionPolicy) error

// ConnectionPolicy decides whether a request may cross a connection.
//
// The zero value refuses plain http to every host on the network, so a caller that builds no policy fails closed.
// Plain http to a loopback host needs no opt-in, because that request reaches no network.
type ConnectionPolicy struct {
	// insecure permits a request to cross plain http to a host on the network, which sends it in clear text.
	insecure bool
}

// NewConnectionPolicy returns the policy the options and the environment state.
//
// Either source opts in on its own, so an environment stating false does not withdraw WithInsecureConnection. An
// environment value stating neither true nor false is refused, so a typo cannot read as permission.
//
// NOTE: It reads the environment, so a caller that wants a policy the environment cannot widen uses the zero value,
// which refuses plain http to every host on the network.
func NewConnectionPolicy(opts ...ConnectionOption) (ConnectionPolicy, error) {
	var policy ConnectionPolicy

	for _, opt := range opts {
		if err := opt(&policy); err != nil {
			return ConnectionPolicy{}, err
		}
	}

	fromEnv, err := insecureConnectionFromEnv()
	if err != nil {
		return ConnectionPolicy{}, err
	}

	policy.insecure = policy.insecure || fromEnv

	return policy, nil
}

// WithInsecureConnection permits a request to cross plain http to a host on the network,
// which sends it in clear text.
func WithInsecureConnection() ConnectionOption {
	return func(p *ConnectionPolicy) error {
		p.insecure = true

		return nil
	}
}

// CheckAddr returns an error when a request may not cross the network the address states.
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

// CheckURL returns an error when a request may not cross the network rawURL states.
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

// insecureConnectionFromEnv reports whether the environment opts in to plain http to a host on the network.
func insecureConnectionFromEnv() (bool, error) {
	value := os.Getenv(env.InsecureConnection)
	if value == "" {
		return false, nil
	}

	allowed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s must be true or false, not %s", env.InsecureConnection, value)
	}

	return allowed, nil
}
