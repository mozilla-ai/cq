"""Tests for the connection policy the discovery resolver applies.

These mirror ``sdk/go/discovery/connection_test.go``, because the ordered pair of checks around a resolution is one
rule that both SDKs have to apply the same way.
"""

from __future__ import annotations

import json

import httpx
import pytest

from cq.discovery import Resolver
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
