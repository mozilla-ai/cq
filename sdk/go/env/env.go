// Package env names the environment variables cq reads.
//
// A variable name is part of cq's configuration contract, so each one is declared here and referenced everywhere else,
// by the CLI as well.
// Written as a literal at each point of use, the same name ends up spelled out in several packages,
// and a rename in one of them diverges without failing anything.
package env

// The environment variables cq reads.
const (
	// Addr is the remote node address, including its scheme.
	Addr = "CQ_ADDR"

	// APIKey is the credential presented to the remote node.
	APIKey = "CQ_API_KEY" // pragma: allowlist secret

	// ConfigDir overrides the directory holding the CLI's configuration and credentials.
	ConfigDir = "CQ_CONFIG_DIR"

	// InsecureConnection opts in to sending a credential over plain http to a host on the network.
	InsecureConnection = "CQ_INSECURE_CONNECTION"

	// InstallBinary overrides the cq path written into a host's MCP config.
	//
	// NOTE: Set it to an absolute path when a wrapper sits in front of the real binary.
	InstallBinary = "CQ_INSTALL_BINARY"

	// LocalDatabaseURL is the connection URL of the local store.
	LocalDatabaseURL = "CQ_LOCAL_DATABASE_URL"

	// LocalDBPath is the file path of the local SQLite store.
	LocalDBPath = "CQ_LOCAL_DB_PATH"

	// Timeout is the CLI operation timeout.
	Timeout = "CQ_TIMEOUT"

	// XDGCacheHome is the XDG base directory for cached data.
	XDGCacheHome = "XDG_CACHE_HOME"

	// XDGConfigHome is the XDG base directory for configuration.
	XDGConfigHome = "XDG_CONFIG_HOME"

	// XDGDataHome is the XDG base directory for stored data.
	XDGDataHome = "XDG_DATA_HOME"
)
