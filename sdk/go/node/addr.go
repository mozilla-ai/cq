package node

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// loopbackHost is the only name that counts as loopback.
// Resolvers disagree over names beneath it, so none of those count.
const loopbackHost = "localhost"

// maxAddrBytes bounds a node address, so an oversized value never reaches the parser.
const maxAddrBytes = 2048

// A port is a decimal number in this range, lowest first.
const (
	minPort = 1
	maxPort = 65535
)

// The schemes a node address may use.
const (
	schemeHTTP  scheme = "http"
	schemeHTTPS scheme = "https"
)

// trimmed holds the characters stripped from both ends of a node address,
// so a value pasted or read from a file does not have to be exact.
//
// NOTE: The set is spelled out rather than taken from unicode.IsSpace,
// because the Python SDK has to strip exactly the same characters.
const trimmed = " \t\n\v\f\r"

// defaultPorts holds the port each permitted scheme implies.
// A scheme absent from it is not permitted.
var defaultPorts = map[scheme]string{
	schemeHTTP:  "80",
	schemeHTTPS: "443",
}

// Addr is a node address in normalized form.
// Addresses naming the same node compare equal, and the zero value names no node.
type Addr struct {
	// host is the lowercased host, without trailing dots, port or brackets.
	host string

	// normalized is the whole address in canonical form.
	normalized string

	// scheme is the scheme the address uses.
	scheme scheme
}

// Addrs is a list of node addresses.
type Addrs []Addr

// scheme is a URL scheme a node address may use.
type scheme string

// ParseAddr returns raw in normalized form, or an error naming why it is not a node address.
//
// Normalization trims surrounding ASCII whitespace, lowercases the scheme and host, drops trailing dots from the host,
// omits a port the scheme implies, and drops trailing slashes.
// The rest of the path is kept, because a node may be served under one.
func ParseAddr(raw string) (Addr, error) {
	raw, err := usableCharacters(raw)
	if err != nil {
		return Addr{}, err
	}

	// Both delimiters survive parsing as empty components, so they are refused before the parser can discard them.
	if strings.ContainsAny(raw, "?#") {
		return Addr{}, errors.New("node address must contain no query and no fragment")
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return Addr{}, fmt.Errorf("node address is not a valid URL: %w", err)
	}

	addr, err := addrFromURL(parsed)
	if err != nil {
		return Addr{}, err
	}

	return Addr{
		host:       addr.host,
		normalized: addr.normalized + strings.TrimRight(parsed.EscapedPath(), "/"),
		scheme:     addr.scheme,
	}, nil
}

// IsHTTPS reports whether the address states https, so what a request sends it is encrypted in transit.
func (a Addr) IsHTTPS() bool {
	return a.scheme == schemeHTTPS
}

// IsLoopback reports whether a request to the address stays on the machine that sends it.
//
// NOTE: Only loopbackHost and a canonical loopback IP address count.
// Legacy numeric addresses do not, because resolvers disagree over them.
func (a Addr) IsLoopback() bool {
	return isLoopbackHost(a.host)
}

// IsValid reports whether the address names a node.
func (a Addr) IsValid() bool {
	return a.normalized != ""
}

// String returns the normalized address.
func (a Addr) String() string {
	return a.normalized
}

// String returns the addresses separated by commas.
func (a Addrs) String() string {
	parts := make([]string, 0, len(a))
	for _, addr := range a {
		parts = append(parts, addr.String())
	}

	return strings.Join(parts, ", ")
}

// addrFromURL returns the Addr the scheme, host and port of parsed name, with no path.
//
// NOTE: It reads only those three, because a path and a query change neither the node a request reaches nor the
// network it crosses. ParseAddr refuses those separately, where a node address may not carry them.
func addrFromURL(parsed *url.URL) (Addr, error) {
	// A URL carrying credentials is refused rather than presented, because cq chooses what a request authenticates
	// with. RFC 3986 deprecates userinfo, so nothing legitimate names a node this way.
	if parsed.User != nil {
		return Addr{}, errors.New("node address must contain no username and no password")
	}

	addrScheme := scheme(strings.ToLower(parsed.Scheme))
	if addrScheme == "" {
		return Addr{}, fmt.Errorf("node address must start with %s:// or %s://", schemeHTTP, schemeHTTPS)
	}

	defaultPort, permitted := defaultPorts[addrScheme]
	if !permitted {
		return Addr{}, fmt.Errorf(
			"node address scheme %s is not supported, use %s or %s",
			addrScheme,
			schemeHTTP,
			schemeHTTPS,
		)
	}

	host, err := normalizedHost(parsed)
	if err != nil {
		return Addr{}, err
	}

	port, err := canonicalPort(parsed.Port())
	if err != nil {
		return Addr{}, err
	}

	if port == defaultPort {
		port = ""
	}

	return Addr{host: host, normalized: string(addrScheme) + "://" + authority(host, port), scheme: addrScheme}, nil
}

// authority returns the host and port joined, bracketing an IPv6 literal.
//
// NOTE: A zone ID is re-escaped,
// because url.Parse reports the host decoded and a bare percent makes the rebuilt address unparsable.
// The Python SDK needs no such step, because urlsplit leaves the host escaped.
// Both reach the same normalized text.
func authority(host string, port string) string {
	if strings.Contains(host, ":") {
		host = "[" + strings.Replace(host, "%", "%25", 1) + "]"
	}

	if port == "" {
		return host
	}

	return host + ":" + port
}

// canonicalPort returns port with leading zeros removed, or an empty string when there is no port.
func canonicalPort(port string) (string, error) {
	if port == "" {
		return "", nil
	}

	number, err := strconv.ParseUint(port, 10, 64)
	if err != nil || number < minPort || number > maxPort {
		return "", fmt.Errorf("node address port %s must be a number from %d to %d", port, minPort, maxPort)
	}

	return strconv.FormatUint(number, 10), nil
}

// isLoopbackHost reports whether a request to host stays on the machine that sends it.
func isLoopbackHost(host string) bool {
	if host == loopbackHost {
		return true
	}

	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}

// isZonedIPv6 reports whether host is an IPv6 literal with one zone ID.
func isZonedIPv6(host string) bool {
	return strings.Contains(host, ":") && strings.Count(host, "%") == 1
}

// normalizedHost returns the host parsed names, lowercased and without its trailing dots.
//
// NOTE: A host outside ASCII is refused rather than normalized, because several Unicode forms normalize into a URL
// delimiter and so name a different host than they read as. An internationalized name is given in its punycode form.
func normalizedHost(parsed *url.URL) (string, error) {
	if strings.HasSuffix(parsed.Host, ":") {
		return "", errors.New("node address ends in a colon but names no port")
	}

	host := strings.ToLower(strings.TrimRight(parsed.Hostname(), "."))
	if host == "" {
		return "", errors.New("node address names no host")
	}

	for _, r := range host {
		if r > unicode.MaxASCII {
			return "", errors.New("node address host must be ASCII, so give an international name in punycode")
		}
	}

	// NOTE: The parser reports the host decoded, so a percent here came from an escape.
	// Only an IPv6 zone ID may contain one, and String must round-trip because the credential store keys on it.
	if strings.Contains(host, "%") && !isZonedIPv6(host) {
		return "", errors.New("node address must contain no percent escape in its host")
	}

	return host, nil
}

// usableCharacters returns raw trimmed, erroring when it holds a character no address or destination may contain.
//
// NOTE: It is applied before any URL parser sees the value, because a parser may strip a control character
// rather than refuse it, and the two SDKs would then disagree on the same input.
func usableCharacters(raw string) (string, error) {
	raw = strings.Trim(raw, trimmed)
	if raw == "" {
		return "", errors.New("no node address configured")
	}

	if len(raw) > maxAddrBytes {
		return "", fmt.Errorf("node address must be %d bytes or fewer", maxAddrBytes)
	}

	for _, r := range raw {
		if r <= ' ' || r == '\x7f' {
			return "", fmt.Errorf("node address contains a disallowed character %q", r)
		}
	}

	if strings.Contains(raw, `\`) {
		return "", errors.New("node address must not contain a backslash")
	}

	return raw, nil
}
