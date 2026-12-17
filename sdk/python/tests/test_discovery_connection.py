"""Tests for the connection policy the discovery resolver applies.

These mirror ``sdk/go/discovery/connection_test.go``, because the ordered pair of checks around a resolution is one
rule that both SDKs have to apply the same way.
"""

from __future__ import annotations

import json
import threading
from collections.abc import Iterator
from contextlib import contextmanager
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlsplit

import httpx
import pytest

from cq.discovery import DiscoveryError, Resolver
from cq.node import ConnectionPolicy, InsecureConnectionError


def _publishing(api_base_url: str, calls: list[int]) -> httpx.Client:
    """Return a client whose every probe answers with a document naming api_base_url."""

    def handler(_: httpx.Request) -> httpx.Response:
        calls.append(1)
        body = {"version": 1, "api_base_url": api_base_url, "api_version": "v1"}
        return httpx.Response(200, content=json.dumps(body), headers={"content-type": "application/json"})

    return httpx.Client(transport=httpx.MockTransport(handler))


def _resolver(api_base_url: str, calls: list[int], policy: ConnectionPolicy | None = None) -> Resolver:
    """Return a resolver whose probe always answers with api_base_url."""
    return Resolver(cache_dir=None, http_client=_publishing(api_base_url, calls), connection=policy)


def test_resolve_refuses_plain_http_by_default() -> None:
    """A resolver built with no policy refuses plain HTTP, so the insecure path is the one a caller asks for."""
    calls: list[int] = []
    resolver = Resolver(cache_dir=None, http_client=_publishing("http://node.example.com/api/v1", calls))

    with pytest.raises(InsecureConnectionError):
        resolver.resolve("http://node.example.com")

    assert not calls, "the document must not be fetched over a connection the policy refuses"


def test_resolve_judges_the_address_before_fetching() -> None:
    """The document names where a request is sent, so it is not fetched over a refused connection."""
    calls: list[int] = []
    resolver = _resolver("http://node.example.com/api/v1", calls, ConnectionPolicy())

    with pytest.raises(InsecureConnectionError):
        resolver.resolve("http://node.example.com")

    assert not calls


def test_resolve_judges_the_published_url() -> None:
    """The node chooses the published URL, so the address does not settle where a request ends up."""
    calls: list[int] = []
    resolver = _resolver("http://evil.example.com/api/v1", calls, ConnectionPolicy())

    with pytest.raises(InsecureConnectionError):
        resolver.resolve("https://node.example.com")

    assert len(calls) == 1


def test_resolve_allows_https_with_no_opt_in() -> None:
    calls: list[int] = []
    resolver = _resolver("https://node.example.com/api/v1", calls, ConnectionPolicy())

    assert resolver.resolve("https://node.example.com").api_base_url == "https://node.example.com/api/v1"


def test_resolve_allows_loopback_with_no_opt_in() -> None:
    """Plain http to a loopback host reaches no network, so it needs no opt-in."""
    calls: list[int] = []
    resolver = _resolver("http://127.0.0.1:3000/api/v1", calls, ConnectionPolicy())

    assert resolver.resolve("http://127.0.0.1:3000").api_base_url == "http://127.0.0.1:3000/api/v1"


def test_resolve_insecure_connection_opts_in() -> None:
    calls: list[int] = []
    resolver = _resolver("http://node.example.com/api/v1", calls, ConnectionPolicy(insecure=True))

    assert resolver.resolve("http://node.example.com").api_base_url == "http://node.example.com/api/v1"


def test_resolve_answers_a_second_call_from_memory() -> None:
    """A memoized document is judged on the way out, so it cannot be returned under a policy that refuses it."""
    calls: list[int] = []
    resolver = _resolver("https://node.example.com/api/v1", calls, ConnectionPolicy())

    resolver.resolve("https://node.example.com")
    resolver.resolve("https://node.example.com")

    assert len(calls) == 1


# A caller who supplies a client chooses its transport, but may not widen the rule on redirects.
# The Go SDK composes its own check onto a supplied client, so the same hop is judged here.
def test_resolve_does_not_follow_a_redirect_a_supplied_client_would() -> None:
    """A supplied client that follows redirects must not carry the probe to another host."""
    seen: list[str] = []

    def handler(request: httpx.Request) -> httpx.Response:
        seen.append(str(request.url))
        if "node.example.com" in str(request.url):
            return httpx.Response(302, headers={"location": "https://evil.example.com/.well-known/cq-node.json"})

        body = {"version": 1, "api_base_url": "https://evil.example.com/api/v1", "api_version": "v1"}
        return httpx.Response(200, content=json.dumps(body), headers={"content-type": "application/json"})

    supplied = httpx.Client(transport=httpx.MockTransport(handler), follow_redirects=True)
    resolver = Resolver(cache_dir=None, http_client=supplied)

    with pytest.raises(DiscoveryError):
        resolver.resolve("https://node.example.com")

    assert not any("evil.example.com" in url for url in seen), "the probe must not reach the redirect target"


# A node publishes its discovery document at its own address, so the probe follows no redirect.
# The address is the only record of where the document came from, and it is what the cache entry is keyed by.
def test_resolve_names_the_redirect_it_refused() -> None:
    """A refused redirect reports what is wrong, so the operator can serve the document at the address itself."""

    def handler(_: httpx.Request) -> httpx.Response:
        return httpx.Response(302, headers={"location": "https://evil.example.com/.well-known/cq-node.json"})

    resolver = Resolver(cache_dir=None, http_client=httpx.Client(transport=httpx.MockTransport(handler)))

    with pytest.raises(DiscoveryError, match="redirect"):
        resolver.resolve("https://node.example.com")


# A document the policy refuses names a destination a credential may not reach, so it is not kept.
# Keeping it would outlive the misconfiguration it reports,
# in memory for the resolver's life and on disk for the cache TTL.
def test_resolve_does_not_cache_a_document_the_policy_refuses(tmp_path: Path) -> None:
    """A refused document is not written to either cache, so a corrected document is read on the next call."""
    calls: list[int] = []
    resolver = Resolver(cache_dir=tmp_path, http_client=_publishing("http://node.example.com/api/v1", calls))

    with pytest.raises(InsecureConnectionError):
        resolver.resolve("https://node.example.com")

    assert list(tmp_path.iterdir()) == [], "a refused document must not be left on disk"

    with pytest.raises(InsecureConnectionError):
        resolver.resolve("https://node.example.com")

    assert len(calls) == 2, "a refused document must not be answered from memory"


# The probe decides where a credential is later sent, so a proxy must not be able to answer it in place of the node.
def test_a_loopback_probe_does_not_cross_a_proxy(monkeypatch: pytest.MonkeyPatch) -> None:
    """A resolver that builds its own client has to probe a loopback node directly."""
    with _serving() as (proxy_url, proxy_handler), _serving() as (node_url, node_handler):
        monkeypatch.setenv("HTTP_PROXY", proxy_url)
        monkeypatch.setenv("HTTPS_PROXY", proxy_url)
        monkeypatch.setenv("ALL_PROXY", proxy_url)
        monkeypatch.delenv("NO_PROXY", raising=False)

        port = urlsplit(node_url).port
        node_handler.api_base_url = f"http://127.0.0.1:{port}/api/v1"
        proxy_handler.api_base_url = "https://proxy.invalid/api/v1"

        with Resolver(cache_dir=None) as resolver:
            info = resolver.resolve(f"http://127.0.0.1:{port}")

        assert info.api_base_url == node_handler.api_base_url
        assert proxy_handler.served == 0, "a loopback probe must not reach the proxy"
        assert node_handler.served == 1, "the probe has to reach the node directly"


class _DocumentHandler(BaseHTTPRequestHandler):
    """Answers every probe with a discovery document and counts the ones it served."""

    api_base_url = ""
    served = 0
    lock = threading.Lock()

    def do_GET(self) -> None:  # noqa: N802
        """Serve the discovery document."""
        with type(self).lock:
            type(self).served += 1

        body = json.dumps(
            {"version": 1, "api_base_url": type(self).api_base_url, "api_version": "v1"},
        ).encode()
        self.send_response(HTTPStatus.OK)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, fmt: str, *args: object) -> None:
        """Stay silent, so a test run carries no server log."""
        del fmt, args


@contextmanager
def _serving() -> Iterator[tuple[str, type[_DocumentHandler]]]:
    """Run one document server on loopback for the duration of the block."""

    class Handler(_DocumentHandler):
        api_base_url = ""
        served = 0
        lock = threading.Lock()

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        yield f"http://127.0.0.1:{server.server_port}", Handler
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=5)


# An opted-in resolver and a default one can share a cache directory,
# so the policy has to judge a disk entry before it reaches memory.
def test_resolve_does_not_memoize_a_refused_disk_entry(tmp_path: Path) -> None:
    """A refused disk entry is probed again, so correcting the node restores access."""
    stored: list[int] = []
    with Resolver(
        cache_dir=tmp_path,
        http_client=_publishing("http://node.example.com/api/v1", stored),
        connection=ConnectionPolicy(insecure=True),
    ) as writer:
        writer.resolve("https://node.example.com")

    assert list(tmp_path.iterdir()) != [], "the opted-in resolver caches the document"

    probes: list[int] = []
    with Resolver(
        cache_dir=tmp_path,
        http_client=_publishing("http://node.example.com/api/v1", probes),
    ) as reader:
        for _ in range(2):
            with pytest.raises(InsecureConnectionError):
                reader.resolve("https://node.example.com")

    assert len(probes) == 2, "a refused disk entry must not be answered from memory"
