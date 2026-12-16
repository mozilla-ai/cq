"""Node addresses for the cq platform, and the connection rules that govern them.

An ``Addr`` is a node address in normalized form, so two addresses naming the same node compare equal.
``parse_addr`` is the only constructor.

Normalization lowercases the scheme and host, drops trailing dots from the host, omits a port the scheme implies,
and drops trailing slashes.
An IPv6 zone identifier keeps its case, because it is opaque.
The rest of the path is kept, because a node may be served under one.

The connection rules mirror ``sdk/go/node``: a credential may cross an ``https`` connection,
or plain ``http`` to a loopback host because that request reaches no network.
Plain ``http`` to any other host carries the credential in clear text, so it is allowed only on an explicit opt-in.
"""

from __future__ import annotations

import ipaddress
import logging
import string
from dataclasses import dataclass
from urllib.parse import SplitResult, urlsplit

__all__ = [
    "Addr",
    "AddrError",
    "InsecureConnectionError",
    "ConnectionPolicy",
    "parse_addr",
    "connection_policy",
]

# Receives a record when the opt-in permits an unencrypted connection.
# A host that configures no handler sees nothing, because the package installs a NullHandler on "cq".
_DEFAULT_LOGGER = logging.getLogger("cq.node")

# The characters stripped from both ends of a node address,
# so a value pasted or read from a file does not have to be exact.
# The set is spelled out rather than left to str.strip, because the Go SDK strips exactly these.
_TRIMMED = " \t\n\v\f\r"

# The characters a node address may not contain, beyond the space and the control characters.
# RFC 3986 excludes each one from a URI, and a URL parser may percent-encode it rather than refuse it.
# The set is spelled out rather than read from a parser, because the Go SDK refuses exactly these.
_EXCLUDED = '"<>\\^`{|}'

# Upper bound on a node address, to keep an oversized value out of the parser.
_MAX_ADDR_BYTES = 2048

# A port is a decimal number in this range.
_MIN_PORT = 1
_MAX_PORT = 65535

# The only name that counts as loopback.
# Resolvers disagree over names beneath it, so none of those count.
_LOOPBACK_HOST = "localhost"

# The schemes a node address may use.
_SCHEME_HTTP = "http"
_SCHEME_HTTPS = "https"

# The port each permitted scheme implies.
# A scheme absent from it is not permitted.
_DEFAULT_PORTS = {_SCHEME_HTTP: "80", _SCHEME_HTTPS: "443"}

# The only percent escape a host may contain, delimiting an IPv6 zone ID.
_ZONE_ESCAPE = "%25"

# The values Go's strconv.ParseBool accepts, so both SDKs read the same environment variable the same way.
_TRUE_VALUES = frozenset({"1", "t", "T", "TRUE", "true", "True"})
_FALSE_VALUES = frozenset({"0", "f", "F", "FALSE", "false", "False"})


class AddrError(ValueError):
    """Raised when a string is not a node address.

    Subclasses ``ValueError`` so a caller that catches ``ValueError`` at a parsing boundary continues to work.
    """


class InsecureConnectionError(Exception):
    """Raised when a request would have crossed an unencrypted connection.

    It reports a configuration the caller must act on, not a transient failure, so a request it refuses is not retried,
    is not downgraded to a warning, and does not fall back to local storage.

    NOTE: It deliberately subclasses ``Exception`` rather than ``ValueError``,
    because the handlers that absorb a failed remote call catch ``ValueError``.
    """


@dataclass(frozen=True, slots=True)
class Addr:
    """A node address in normalized form.

    Attributes:
        scheme: The scheme the address uses.
        host: The lowercased host, without trailing dots, port or brackets.
        normalized: The whole address in canonical form.
    """

    scheme: str
    host: str
    normalized: str

    def __str__(self) -> str:
        """Return the normalized address."""
        return self.normalized

    @property
    def is_https(self) -> bool:
        """Whether the address states ``https``, so what a request sends it is encrypted in transit.

        Returns:
            Whether the scheme is ``https``.
        """
        return self.scheme == _SCHEME_HTTPS

    @property
    def is_loopback(self) -> bool:
        """Whether a request to the address stays on the machine that sends it.

        Only ``localhost`` and a canonical loopback IP address count.
        Legacy numeric addresses do not, because resolvers disagree over them.

        Returns:
            Whether the request reaches no network.
        """
        return _is_loopback_host(self.host)

    @property
    def is_valid(self) -> bool:
        """Whether the address names a node.

        Returns:
            Whether the address holds a normalized form.
        """
        return bool(self.normalized)


@dataclass(frozen=True)
class ConnectionPolicy:
    """Decides whether a request may cross a connection.

    The default refuses plain ``http`` to every host on the network, so a caller that builds no policy fails closed.
    Plain ``http`` to a loopback host needs no opt-in, because that request reaches no network.
    """

    # Permits a request to cross plain HTTP to a host on the network, which sends it in clear text.
    insecure: bool = False

    # Receives a record each time the opt-in permits an unencrypted connection.
    logger: logging.Logger = _DEFAULT_LOGGER

    def check_addr(self, addr: Addr) -> None:
        """Refuse a request that may not cross the network addr states.

        Args:
            addr: The address to judge.

        Raises:
            InsecureConnectionError: If a request may not cross it.
        """
        if addr.is_https or addr.is_loopback:
            return

        if self.insecure and addr.is_valid:
            self.logger.warning("node: allowing an unencrypted connection to %s", addr)
            return

        raise InsecureConnectionError(
            f"refusing to use an unencrypted connection to {addr}. Use HTTPS or allow an insecure connection"
        )

    def check_url(self, raw: str) -> None:
        """Refuse a request that may not cross the network raw states.

        Only the scheme and the host decide it, because a destination carries a path, a query and credentials
        that a node address may not, and none of those change the network the request crosses.
        A destination this module cannot read is one it cannot judge, so it is refused.

        Args:
            raw: The address or published API base URL to judge.

        Raises:
            InsecureConnectionError: If a request may not cross it.
        """
        try:
            addr = _addr_from_split(urlsplit(_usable_characters(raw)))
        except (AddrError, ValueError) as exc:
            # The destination may be the configured address or the one the node published,
            # so the message blames neither.
            raise InsecureConnectionError(f"the destination is not a usable address: {exc}") from exc
        self.check_addr(addr)

    def proxy_allowed(self, raw: str) -> bool:
        """Whether a request to raw may cross a proxy.

        The rule exempts a loopback destination because the request reaches no network.
        A configured proxy is on the network, so a caller sends such a request direct to keep that exemption true.

        Args:
            raw: The destination to judge.

        Returns:
            Whether a proxy may carry the request.
        """
        try:
            addr = _addr_from_split(urlsplit(_usable_characters(raw)))
        except (AddrError, ValueError):
            # A destination this module cannot read is one it cannot exempt, so the configured proxy stands.
            return True

        return not addr.is_loopback


def _usable_characters(raw: str) -> str:
    """Return raw trimmed, rejecting a character or an escape no address or destination may contain.

    It runs before any URL parser sees the value, because parsers disagree over both. ``urlsplit`` strips a tab
    or a control character rather than refusing it, and it keeps a half-written escape that another parser
    refuses. The two SDKs would then disagree on the same input.

    Args:
        raw: The address or destination to check.

    Returns:
        The trimmed value.

    Raises:
        AddrError: If the value is empty, too long, or holds a disallowed character or escape.
    """
    raw = raw.strip(_TRIMMED)
    if not raw:
        raise AddrError("no node address configured")
    # The cap is in bytes, as the Go SDK measures it, and a character count under the cap can still exceed it.
    # The character check runs first so a pathological input is refused without being encoded.
    if len(raw) > _MAX_ADDR_BYTES or len(raw.encode()) > _MAX_ADDR_BYTES:
        raise AddrError(f"node address must be {_MAX_ADDR_BYTES} bytes or fewer")
    for index, char in enumerate(raw):
        if char <= "\x20" or char >= "\x7f" or char in _EXCLUDED:
            raise AddrError(f"node address contains a disallowed character {char!r}")
        if char == "%" and not _is_percent_escape(raw[index:]):
            raise AddrError("node address contains a percent that begins no escape")
    return raw


def _addr_from_split(parsed: SplitResult) -> Addr:
    """Return the Addr the scheme, host and port of parsed name, with no path.

    It reads only those three, because a path and a query change neither the node a request reaches nor the
    network it crosses. parse_addr refuses those separately, where a node address may not carry them.

    Args:
        parsed: The split destination or address.

    Returns:
        The Addr naming the same node, without a path.

    Raises:
        AddrError: If it names no node this module can judge.
    """
    # A URL carrying credentials is refused rather than presented, because cq chooses what a request authenticates
    # with. RFC 3986 deprecates userinfo, so nothing legitimate names a node this way.
    if parsed.username is not None or parsed.password is not None:
        raise AddrError("node address must contain no username and no password")

    scheme = parsed.scheme.lower()
    if not scheme:
        raise AddrError(f"node address must start with {_SCHEME_HTTP}:// or {_SCHEME_HTTPS}://")
    default_port = _DEFAULT_PORTS.get(scheme)
    if default_port is None:
        raise AddrError(f"node address scheme {scheme} is not supported, use {_SCHEME_HTTP} or {_SCHEME_HTTPS}")

    host = _normalized_host(parsed)

    port = _canonical_port(parsed)
    if port == default_port:
        port = ""

    return Addr(scheme=scheme, host=host, normalized=f"{scheme}://{_authority(host, port)}")


def _is_loopback_host(host: str) -> bool:
    """Whether a request to host stays on the machine that sends it.

    Args:
        host: The normalized host.

    Returns:
        Whether the request reaches no network.
    """
    if host == _LOOPBACK_HOST:
        return True
    try:
        address = ipaddress.ip_address(host)
    except ValueError:
        return False
    # An IPv4-mapped IPv6 address is read as the address it maps,
    # because not every interpreter reports the mapping itself as loopback.
    if isinstance(address, ipaddress.IPv6Address) and address.ipv4_mapped is not None:
        address = address.ipv4_mapped
    return address.is_loopback


def _is_percent_escape(raw: str) -> bool:
    """Report whether raw opens with a percent escape, which is a percent and two hexadecimal digits.

    Args:
        raw: The text to read, starting at the percent.

    Returns:
        True if raw opens with a percent escape.
    """
    if len(raw) < 3:
        return False
    return all(char in string.hexdigits for char in raw[1:3])


def _normalized_host(parsed: SplitResult) -> str:
    """Return the host parsed names, lowercased and without the trailing dots of its name.

    A host outside ASCII is refused rather than normalized, because several Unicode forms normalize into a URL
    delimiter and so name a different host than they read as. An internationalized name is given in its punycode form.

    Args:
        parsed: The split destination or address.

    Returns:
        The normalized host.

    Raises:
        AddrError: If it names no host this module can judge.
    """
    if parsed.netloc.endswith(":"):
        raise AddrError("node address ends in a colon but names no port")

    host = parsed.hostname or ""
    if not host.isascii():
        raise AddrError("node address host must be ASCII, so give an international name in punycode")
    if "%" in host and not _is_zoned_ipv6(parsed.netloc, host):
        raise AddrError("node address must contain no percent escape in its host")

    # A zone ID is opaque, so only the name ahead of it is case-insensitive,
    # and a trailing dot inside it names a different zone.
    name, separator, zone = host.partition("%")

    name = name.rstrip(".")
    if not name:
        raise AddrError("node address names no host")

    return name.lower() + separator + zone


def parse_addr(raw: str) -> Addr:
    """Parse a node address into normalized form.

    Args:
        raw: The address to read.

    Returns:
        The address in normalized form.

    Raises:
        AddrError: If the string is not a node address.
    """
    # NOTE: No rejection echoes raw,
    # because an address can hold a token in its query string and the message may be logged.
    raw = _usable_characters(raw)
    # Both delimiters survive parsing as empty components, so they are refused before the parser can discard them.
    if "?" in raw or "#" in raw:
        raise AddrError("node address must contain no query and no fragment")

    try:
        parsed = urlsplit(raw)
        path = parsed.path
    except ValueError as exc:
        # NOTE: urlsplit raises a bare ValueError for a bracketed host that is not an IP.
        # Every rejection has to be an AddrError, because the connection refusal wraps that and nothing else.
        raise AddrError("node address is not a valid URL") from exc

    addr = _addr_from_split(parsed)

    return Addr(scheme=addr.scheme, host=addr.host, normalized=addr.normalized + path.rstrip("/"))


def connection_policy(
    *,
    insecure_connection: bool = False,
    logger: logging.Logger | None = None,
) -> ConnectionPolicy:
    """Create a ConnectionPolicy from insecure_connection.

    Args:
        insecure_connection: Whether a request may cross plain HTTP to a host on the network, which sends it in clear
            text. The default refuses the connection.
        logger: Receives a record each time the opt-in permits an unencrypted connection.
            Defaults to ``logging.getLogger("cq.node")``.

    Returns:
        The policy deciding whether a request may cross a connection.
    """
    if logger is None:
        return ConnectionPolicy(insecure=insecure_connection)

    return ConnectionPolicy(insecure=insecure_connection, logger=logger)


def _authority(host: str, port: str) -> str:
    """Return the host and port joined, bracketing an IPv6 literal.

    NOTE: An IPv6 zone ID needs no escaping here, because ``urlsplit`` leaves the host escaped.
    """
    if ":" in host:
        host = f"[{host}]"
    return host if not port else f"{host}:{port}"


def _canonical_port(parsed: SplitResult) -> str:
    """Return the port with leading zeros removed.

    NOTE: It takes the split URL, not the port text,
    because urlsplit owns reading a port out of an authority that may be a bracketed IPv6 literal.
    The Go helper takes the text, because url.Parse hands it over separately.

    Args:
        parsed: The split URL to read.

    Returns:
        The port, or an empty string when there is no port.

    Raises:
        AddrError: If the port is not a number in the permitted range.
    """
    try:
        port = parsed.port
    except ValueError as exc:
        # NOTE: urlsplit raises rather than returning the text,
        # so the offending port is read back from the authority for the message.
        offending = parsed.netloc.rpartition(":")[2]
        raise AddrError(f"node address port {offending} must be a number from {_MIN_PORT} to {_MAX_PORT}") from exc
    if port is None:
        return ""
    if not _MIN_PORT <= port <= _MAX_PORT:
        raise AddrError(f"node address port {port} must be a number from {_MIN_PORT} to {_MAX_PORT}")
    return str(port)


def _is_zoned_ipv6(netloc: str, host: str) -> bool:
    """Return whether host is a bracketed IPv6 literal with one zone ID."""
    return "[" in netloc and host.count("%") == 1 and _ZONE_ESCAPE in host
