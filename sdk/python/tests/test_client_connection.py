"""Tests for how the client handles a refusal.

The resolver decides whether a connection may be used, which
``tests/test_discovery_connection.py`` covers. What the client owns is surfacing a refusal rather than carrying it as
a warning or answering from local storage.
"""

from __future__ import annotations

from pathlib import Path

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


def test_insecure_connection_rejects_an_unreadable_value(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    """A typo cannot read as permission to use an unencrypted connection."""
    monkeypatch.setenv(env.INSECURE_CONNECTION, "yes-please")
    with pytest.raises(ValueError, match=env.INSECURE_CONNECTION):
        Client(addr="https://node.example.com", local_db_path=tmp_path / "local.db")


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
        discovery_http = client._discovery_http  # noqa: SLF001
        api_http = client._http  # noqa: SLF001
        assert discovery_http is not None, "configuring an address builds the discovery client"
        assert api_http is not None, "configuring an address builds the API client"
        discovery_headers = discovery_http.headers
        api_headers = api_http.headers
    assert "authorization" not in discovery_headers
    assert api_headers["authorization"] == "Bearer secret"
