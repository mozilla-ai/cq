"""The environment variables cq reads.

A variable name is part of cq's configuration contract, so each one is declared here and referenced everywhere else.
Written as a literal at each point of use, the same name ends up spelled out in several modules,
and a rename in one of them diverges without failing anything.

This module mirrors ``sdk/go/env``.
"""

from __future__ import annotations

__all__ = [
    "ADDR",
    "API_KEY",
    "CONFIG_DIR",
    "INSECURE_CONNECTION",
    "INSTALL_BINARY",
    "LOCAL_DATABASE_URL",
    "LOCAL_DB_PATH",
    "TIMEOUT",
    "XDG_CACHE_HOME",
    "XDG_CONFIG_HOME",
    "XDG_DATA_HOME",
]

# The remote node address, including its scheme.
ADDR = "CQ_ADDR"

# The credential presented to the remote node.
API_KEY = "CQ_API_KEY"  # pragma: allowlist secret

# Overrides the directory holding the CLI's configuration and credentials.
CONFIG_DIR = "CQ_CONFIG_DIR"

# Opts in to sending a credential over plain HTTP to a host on the network.
INSECURE_CONNECTION = "CQ_INSECURE_CONNECTION"

# Overrides the cq path written into a host's MCP config.
INSTALL_BINARY = "CQ_INSTALL_BINARY"

# The connection URL of the local store.
LOCAL_DATABASE_URL = "CQ_LOCAL_DATABASE_URL"

# The file path of the local SQLite store.
LOCAL_DB_PATH = "CQ_LOCAL_DB_PATH"

# The CLI operation timeout.
TIMEOUT = "CQ_TIMEOUT"

# The XDG base directory for cached data.
XDG_CACHE_HOME = "XDG_CACHE_HOME"

# The XDG base directory for configuration.
XDG_CONFIG_HOME = "XDG_CONFIG_HOME"

# The XDG base directory for stored data.
XDG_DATA_HOME = "XDG_DATA_HOME"
