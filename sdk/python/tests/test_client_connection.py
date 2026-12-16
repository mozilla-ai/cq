"""Tests for how the client handles a refusal.

The resolver decides whether a connection may be used, which
``tests/test_discovery_connection.py`` covers. What the client owns is surfacing a refusal rather than carrying it as
a warning or answering from local storage.
"""

from __future__ import annotations

import logging
import threading
from collections.abc import Iterator
from contextlib import contextmanager
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlsplit

import pytest

from cq import Client, InsecureConnectionError, env
from cq.discovery import NodeInfo


class RefusingResolver:
    """Refuses every address the way a resolver built with a strict policy does."""

    def resolve(self, addr: str) -> NodeInfo:
        """Raise the refusal a strict policy produces.

        Args:
            addr: The address that was refused.

        Raises:
            InsecureConnectionError: Always.
        """
        raise InsecureConnectionError(f"refusing to use an unencrypted connection to {addr}")

    def close(self) -> None:
        """Release nothing, so the client can close this double like a real resolver."""


def _refusing_client(tmp_path: Path) -> Client:
    """Return a client whose remote refuses every resolution."""
    return Client(
        addr="https://node.example.com",
        local_db_path=tmp_path / "local.db",
        _resolver=RefusingResolver(),  # type: ignore[arg-type]
    )


def test_insecure_connection_error_is_not_absorbed_as_a_remote_failure() -> None:
    """The handlers that absorb a failed remote call catch these two bases."""
    assert not issubclass(InsecureConnectionError, ValueError)
    assert not issubclass(InsecureConnectionError, OSError)


def test_query_surfaces_a_refusal(tmp_path: Path) -> None:
    """query carries a failed remote call as a warning a caller may never read."""
    with _refusing_client(tmp_path) as client, pytest.raises(InsecureConnectionError):
        client.query(domains=["api"])


def test_status_surfaces_a_refusal(tmp_path: Path) -> None:
    """status carries a failed remote call as a warning for the same reason."""
    with _refusing_client(tmp_path) as client, pytest.raises(InsecureConnectionError):
        client.status()


def test_propose_surfaces_a_refusal_without_falling_back(tmp_path: Path) -> None:
    """A configuration to act on is not a remote that may come back, so the unit is not stored locally."""
    with _refusing_client(tmp_path) as client, pytest.raises(InsecureConnectionError):
        client.propose(
            summary="Refused",
            detail="Checking that a refusal is not a fallback.",
            action="Observe the refusal.",
            domains=["api"],
        )


def test_the_discovery_client_carries_no_credential(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    """Discovery runs before any node has been judged, so it carries nothing."""
    monkeypatch.setenv(env.API_KEY, "secret")  # pragma: allowlist secret
    with Client(addr="https://node.example.com", local_db_path=tmp_path / "local.db") as client:
        resolver = client._resolver  # noqa: SLF001
        assert resolver is not None, "configuring an address builds the resolver"
        probe_headers = [resolver._http.headers]  # noqa: SLF001
        if resolver._direct_http is not None:  # noqa: SLF001
            probe_headers.append(resolver._direct_http.headers)  # noqa: SLF001

        api_clients = {"proxied": client._http, "direct": client._direct_http}  # noqa: SLF001
        for label, api_http in api_clients.items():
            assert api_http is not None, f"configuring an address builds the {label} API client"
            assert api_http.headers["authorization"] == "Bearer secret", f"the {label} client sends the credential"

    for headers in probe_headers:
        assert "authorization" not in headers


def test_a_supplied_logger_receives_the_connection_records(tmp_path: Path) -> None:
    """A caller that supplies a logger also receives the records the connection rules produce."""
    logger = logging.getLogger("cq.test.connection")
    with Client(local_db_path=tmp_path / "local.db", logger=logger, insecure_connection=True) as client:
        assert client._connection.logger is logger  # noqa: SLF001


class _StaticResolver:
    """Resolves every address to one fixed node, so a test controls where a request goes."""

    def __init__(self, api_base_url: str) -> None:
        self._api_base_url = api_base_url

    def resolve(self, addr: str) -> NodeInfo:
        """Return the fixed node.

        Args:
            addr: The address being resolved, which this double ignores.

        Returns:
            The node this double was built with.
        """
        del addr

        return NodeInfo(version=1, api_base_url=self._api_base_url, api_version="v1")

    def close(self) -> None:
        """Release nothing, so the client can close this double like a real resolver."""


class _CountingHandler(BaseHTTPRequestHandler):
    """Answers every request with an empty envelope and counts the ones it served."""

    served = 0
    lock = threading.Lock()

    def do_GET(self) -> None:  # noqa: N802
        """Serve a GET the way the knowledge API does."""
        self._answer()

    def log_message(self, fmt: str, *args: object) -> None:
        """Stay silent, so a test run carries no server log."""
        del fmt, args

    def _answer(self) -> None:
        with type(self).lock:
            type(self).served += 1

        body = b'{"data": [], "total": 0}'
        self.send_response(HTTPStatus.OK)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


@contextmanager
def _serving() -> Iterator[tuple[str, type[_CountingHandler]]]:
    """Run one counting server on loopback for the duration of the block."""

    class Handler(_CountingHandler):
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


# A loopback destination is exempt from the encryption rule because the request reaches no network.
# A configured proxy is on the network, so the client must not send such a request through one.
@pytest.mark.parametrize("host", ["127.0.0.1", "localhost", "localhost."])
def test_a_loopback_request_does_not_cross_a_proxy(
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
    host: str,
) -> None:
    """Every loopback spelling the policy exempts has to reach the node directly."""
    with _serving() as (proxy_url, proxy_handler), _serving() as (node_url, node_handler):
        monkeypatch.setenv("HTTP_PROXY", proxy_url)
        monkeypatch.setenv("HTTPS_PROXY", proxy_url)
        monkeypatch.setenv("ALL_PROXY", proxy_url)
        monkeypatch.delenv("NO_PROXY", raising=False)
        monkeypatch.setenv(env.API_KEY, "secret")  # pragma: allowlist secret

        port = urlsplit(node_url).port
        api_base_url = f"http://{host}:{port}/api/v1"

        with Client(
            addr=api_base_url,
            local_db_path=tmp_path / "local.db",
            _resolver=_StaticResolver(api_base_url),  # type: ignore[arg-type]
        ) as client:
            client._remote_stats()

        assert proxy_handler.served == 0, "a loopback request must not reach the proxy"
        assert node_handler.served == 1, "the request has to reach the node directly"
