"""Tests for cq.node.

The tables come from ``sdk/testdata/node_addr_cases.json``, which the Go suite reads as well.
A case added on either side is exercised by both, so a drift between the SDKs fails a test rather than reaching a user.
"""

from __future__ import annotations

import json
import logging
from pathlib import Path

import pytest

from cq.node import (
    Addr,
    AddrError,
    ConnectionPolicy,
    InsecureConnectionError,
    connection_policy,
    parse_addr,
)

_CASES_PATH = Path(__file__).parents[2] / "testdata" / "node_addr_cases.json"


def _shared_cases() -> dict[str, list]:
    """Return the cases both SDKs read.

    Every table is required to be non-empty,
    so a moved or renamed file fails here rather than passing as a run over zero cases.

    Returns:
        The tables, keyed by name.
    """
    cases = json.loads(_CASES_PATH.read_text())
    for name in (
        "allowed_without_opt_in",
        "idempotent",
        "loopback",
        "normalized",
        "not_loopback",
        "rejected",
    ):
        assert cases.get(name), f"the shared cases hold no {name}"
    return cases


CASES = _shared_cases()

LOOPBACK_ADDRS = CASES["loopback"]
NON_LOOPBACK_ADDRS = CASES["not_loopback"]
IDEMPOTENT = CASES["idempotent"]
ALLOWED_WITHOUT_OPT_IN = [(c["raw"], c["allowed"]) for c in CASES["allowed_without_opt_in"]]
NORMALIZED = [(c["name"], c["raw"], c["want"]) for c in CASES["normalized"]]
REJECTED = [(c["name"], c["raw"]) for c in CASES["rejected"]]


@pytest.mark.parametrize("raw", LOOPBACK_ADDRS)
def test_is_loopback_accepts_loopback_hosts(raw: str) -> None:
    assert parse_addr(raw).is_loopback is True


def test_is_loopback_rejects_names_under_localhost_and_legacy_numeric_forms() -> None:
    for raw in NON_LOOPBACK_ADDRS:
        assert parse_addr(raw).is_loopback is False, raw


@pytest.mark.parametrize(
    ("raw", "https"),
    [
        ("https://example.com", True),
        ("https://localhost:300", True),
        ("http://example.com", False),
        ("http://localhost:3000", False),
    ],
)
def test_is_https(raw: str, https: bool) -> None:
    assert parse_addr(raw).is_https is https


@pytest.mark.parametrize(("raw", "allowed"), ALLOWED_WITHOUT_OPT_IN)
def test_check_addr_without_opt_in(raw: str, allowed: bool) -> None:
    policy = ConnectionPolicy()
    if allowed:
        policy.check_addr(parse_addr(raw))
        return
    with pytest.raises(InsecureConnectionError):
        policy.check_addr(parse_addr(raw))


@pytest.mark.parametrize("raw", [raw for raw, _ in ALLOWED_WITHOUT_OPT_IN])
def test_check_addr_with_opt_in_accepts_every_parsed_address(raw: str) -> None:
    ConnectionPolicy(insecure=True).check_addr(parse_addr(raw))


def test_check_addr_reports_the_opt_in(caplog: pytest.LogCaptureFixture) -> None:
    """The opt-in is the only reason a request reaches a host on the network in clear text.

    A host that configured the logger is told each time it is used.
    """
    with caplog.at_level(logging.WARNING, logger="cq.node"):
        ConnectionPolicy(insecure=True).check_addr(parse_addr("http://node.example.com"))
    assert "unencrypted connection" in caplog.text
    assert "node.example.com" in caplog.text


def test_check_addr_reports_nothing_when_encrypted(caplog: pytest.LogCaptureFixture) -> None:
    """Encryption allows the request on its own, so the opt-in decided nothing."""
    with caplog.at_level(logging.WARNING, logger="cq.node"):
        ConnectionPolicy(insecure=True).check_addr(parse_addr("https://node.example.com"))
    assert caplog.text == ""


def test_check_addr_refuses_an_address_naming_no_node() -> None:
    """No opt-in may let a credential cross an address that names no node."""
    names_no_node = Addr(scheme="", host="", normalized="")
    for policy in (ConnectionPolicy(), ConnectionPolicy(insecure=True)):
        with pytest.raises(InsecureConnectionError):
            policy.check_addr(names_no_node)


def test_check_url_refuses_an_unreadable_destination() -> None:
    """A destination the module cannot read is one it cannot judge."""
    with_credentials = "https://user:pass@api.example.com/api/v1"  # pragma: allowlist secret
    for raw in ("node.example.com", "", "http://[notanip]", "ftp://node.example.com", with_credentials):
        with pytest.raises(InsecureConnectionError):
            ConnectionPolicy().check_url(raw)


def test_check_url_judges_only_scheme_and_host() -> None:
    """A destination carries a path and a query that a node address may not."""
    permitted = (
        "https://api.example.com/api/v1",
        "https://api.example.com/api/v1?tenant=acme",
        "https://api.example.com/api/v1#section",
        "http://localhost:3000/api/v1?tenant=acme",
        # A node address is capped in length, and a destination's path and query are not held to that cap.
        "https://api.example.com/api/v1?tenant=" + "a" * 2100,
    )
    for raw in permitted:
        ConnectionPolicy().check_url(raw)

    with pytest.raises(InsecureConnectionError):
        ConnectionPolicy().check_url("http://api.example.com/api/v1?tenant=acme")


def test_parse_addr_refuses_an_address_over_the_byte_cap() -> None:
    """Only a node address carries the cap, so moving it out of the shared character check must not drop it."""
    with pytest.raises(AddrError, match="2048 bytes or fewer"):
        parse_addr("https://api.example.com/" + "a" * 2100)


def test_parse_addr_reports_an_unpaired_surrogate_as_an_addr_error() -> None:
    """Every rejection parse_addr documents arrives as AddrError."""
    with pytest.raises(AddrError):
        parse_addr("https://node.example.com/\ud800")


@pytest.mark.parametrize(("name", "raw", "want"), NORMALIZED, ids=[name for name, _, _ in NORMALIZED])
def test_parse_addr_normalizes(name: str, raw: str, want: str) -> None:
    assert str(parse_addr(raw)) == want


@pytest.mark.parametrize(("name", "raw"), REJECTED, ids=[name for name, _ in REJECTED])
def test_parse_addr_rejects(name: str, raw: str) -> None:
    with pytest.raises(AddrError):
        parse_addr(raw)


@pytest.mark.parametrize("raw", IDEMPOTENT)
def test_parse_addr_is_idempotent(raw: str) -> None:
    once = parse_addr(raw)
    assert parse_addr(str(once)) == once


def test_equivalent_addresses_compare_equal() -> None:
    assert parse_addr("HTTPS://X.COM.:443/cq/") == parse_addr("https://x.com/cq")


def test_addr_is_immutable() -> None:
    addr = parse_addr("https://example.com")
    with pytest.raises(AttributeError):
        addr.scheme = "http"  # type: ignore[misc]


def test_addr_error_is_a_value_error() -> None:
    assert issubclass(AddrError, ValueError)


def test_addr_is_hashable_so_it_can_key_a_mapping() -> None:
    addr = parse_addr("https://example.com")
    assert {addr: "held"}[parse_addr("https://example.com/")] == "held"


def test_addr_exposes_its_normalized_parts() -> None:
    addr = parse_addr("HTTPS://EXAMPLE.COM.:443/cq/")
    assert isinstance(addr, Addr)
    assert addr.scheme == "https"
    assert addr.host == "example.com"
    assert addr.normalized == "https://example.com/cq"


# A value an argument supplies wins over the default, which refuses the connection.
# The Go SDK pins the same three cases.
@pytest.mark.parametrize(
    ("supplied", "allowed"),
    [
        (None, False),
        (True, True),
        (False, False),
    ],
)
def test_connection_policy_a_supplied_value_wins_over_the_default(
    supplied: bool | None,
    allowed: bool,
) -> None:
    policy = connection_policy() if supplied is None else connection_policy(insecure_connection=supplied)

    if allowed:
        policy.check_url("http://node.example.com")
        return

    with pytest.raises(InsecureConnectionError):
        policy.check_url("http://node.example.com")
