"""Tests for cq.env.

The fixture at ``sdk/testdata/env_names.json`` is read by the Go suite as well,
so a variable added to one SDK is added to the other.
"""

from __future__ import annotations

import json
from pathlib import Path

from cq import env

_FIXTURE = Path(__file__).parents[2] / "testdata" / "env_names.json"


def _shared_names() -> list[str]:
    """Return the variable names both SDKs declare.

    Returns:
        The names, sorted.

    Raises:
        AssertionError: If the fixture names none, so a moved file fails here
            rather than passing as a comparison against nothing.
    """
    names = json.loads(_FIXTURE.read_text())["names"]
    assert names, "the fixture names no variable"
    return sorted(names)


def test_names_match_the_shared_fixture() -> None:
    assert sorted(getattr(env, name) for name in env.__all__) == _shared_names()


def test_every_declared_name_is_exported() -> None:
    """A name added to the module without reaching __all__ fails here."""
    declared = {
        name for name in dir(env) if name.isupper() and isinstance(getattr(env, name), str) and not name.startswith("_")
    }
    assert declared == set(env.__all__)
