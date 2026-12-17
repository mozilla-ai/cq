package node

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
)

// maxRedirects caps a redirect chain, as Go's own default policy does.
const maxRedirects = 10

// ConnectionOption configures a ConnectionPolicy.
type ConnectionOption func(*connectionOptions) error

// ConnectionPolicy decides whether a request may cross a connection.
//
// The zero value refuses plain HTTP to every host on the network, so a caller that builds no policy fails closed.
// Plain http to a loopback host needs no opt-in, because that request reaches no network.
type ConnectionPolicy struct {
	// insecure permits a request to cross plain HTTP to a host on the network, which sends it in clear text.
	insecure bool

	// logger receives a record each time the opt-in permits an unencrypted connection.
	logger *slog.Logger
}

// connectionOptions holds resolved configuration for a ConnectionPolicy.
// Defaults live in defaultOptions. WithX functions override them.
type connectionOptions struct {
	// insecure is the value WithInsecureConnection set, or false when it was not supplied.
	insecure bool

	// logger is the value WithLogger set, or the default when it was not supplied.
	logger *slog.Logger
}

// NewConnectionPolicy creates a ConnectionPolicy from opts.
// An option not supplied takes its default, which each With function documents.
func NewConnectionPolicy(opts ...ConnectionOption) (ConnectionPolicy, error) {
	cfg := defaultOptions()

	for _, opt := range opts {
		if err := opt(&cfg); err != nil {
			return ConnectionPolicy{}, err
		}
	}

	return ConnectionPolicy(cfg), nil
}

// WithInsecureConnection sets whether a request may cross plain HTTP to a host on the network,
// which sends it in clear text.
//
// The default refuses the connection.
func WithInsecureConnection(allowed bool) ConnectionOption {
	return func(c *connectionOptions) error {
		c.insecure = allowed

		return nil
	}
}

// WithLogger installs a structured logger for connection diagnostics.
//
// The default discards every record, so a caller that installs none stays silent.
func WithLogger(l *slog.Logger) ConnectionOption {
	return func(c *connectionOptions) error {
		if l == nil {
			return fmt.Errorf("logger cannot be nil")
		}

		c.logger = l

		return nil
	}
}

// CheckAddr returns an error when a credential may not cross a connection to addr.
func (p ConnectionPolicy) CheckAddr(addr Addr) error {
	if addr.IsHTTPS() || addr.IsLoopback() {
		return nil
	}

	if p.insecure && addr.IsValid() {
		p.logger.Warn("node: allowing an unencrypted connection", "addr", addr)

		return nil
	}

	return fmt.Errorf("%w to %s. Use HTTPS or allow an insecure connection", ErrInsecureConnection, addr)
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

// Proxy returns a proxy function for http.Transport that sends a loopback request direct.
//
// NOTE: The rule exempts a loopback request because it reaches no network.
// A configured proxy is on the network, so a caller must install this alongside CheckRedirect.
func (p ConnectionPolicy) Proxy() func(req *http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		if req.URL != nil {
			// A destination this package cannot read is one it cannot exempt, so it keeps the configured proxy.
			if addr, err := addrFromURL(req.URL); err == nil && addr.IsLoopback() {
				return nil, nil
			}
		}

		return http.ProxyFromEnvironment(req)
	}
}

// defaultOptions returns the value a policy takes for every option that was not supplied.
// This is the single source of truth for default values:
// The logger discards every record so the package is silent under MCP-over-stdio usage.
func defaultOptions() connectionOptions {
	return connectionOptions{
		logger: slog.New(slog.DiscardHandler),
	}
}
