package cq

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mozilla-ai/cq/sdk/go/env"
	"github.com/mozilla-ai/cq/sdk/go/node"
)

// defaultClientTimeout is the HTTP request timeout used when no override is provided.
const defaultClientTimeout = 5 * time.Second

// clientConfig holds resolved configuration for a Client instance.
type clientConfig struct {
	addr        string
	apiKey      string
	localDBPath string
	localDBURL  string
	store       Store
	timeout     time.Duration
	logger      *slog.Logger

	// connection decides whether a request may cross a connection.
	connection node.ConnectionPolicy

	// connectionOpts collect the options the policy is built from.
	connectionOpts []node.ConnectionOption
}

// ClientOption configures a Client.
type ClientOption func(*clientConfig) error

// DefaultTimeout is the default HTTP request timeout.
func DefaultTimeout() time.Duration {
	return defaultClientTimeout
}

// ResolvedLocalDBPath returns the local database path after applying
// environment variable resolution.
// Use this when you need the path without opening a full Client.
func ResolvedLocalDBPath(opts ...ClientOption) (string, error) {
	cfg, err := resolveConfig(opts...)
	if err != nil {
		return "", err
	}

	return cfg.localDBPath, nil
}

// WithAddr overrides the CQ_ADDR environment variable.
func WithAddr(addr string) ClientOption {
	return func(c *clientConfig) error {
		addr = strings.TrimSpace(addr)
		if addr == "" {
			return fmt.Errorf("addr cannot be empty")
		}

		c.addr = addr
		return nil
	}
}

// WithAPIKey overrides the CQ_API_KEY environment variable.
func WithAPIKey(key string) ClientOption {
	return func(c *clientConfig) error {
		key = strings.TrimSpace(key)
		if key == "" {
			return fmt.Errorf("API key cannot be empty")
		}

		c.apiKey = key // pragma: allowlist secret
		return nil
	}
}

// WithInsecureConnection permits a credential to cross plain HTTP to a host on the network,
// which sends it in clear text.
func WithInsecureConnection(allowed bool) ClientOption {
	return func(c *clientConfig) error {
		c.connectionOpts = append(c.connectionOpts, node.WithInsecureConnection(allowed))

		return nil
	}
}

// WithLocalDBPath overrides the CQ_LOCAL_DB_PATH environment variable.
// Expands a leading ~ to the user's home directory.
func WithLocalDBPath(path string) ClientOption {
	return func(c *clientConfig) error {
		path = strings.TrimSpace(path)
		if path == "" {
			return fmt.Errorf("local DB path cannot be empty")
		}

		expanded, err := expandHome(path)
		if err != nil {
			return err
		}

		c.localDBPath = expanded
		return nil
	}
}

// WithLogger installs a structured logger for SDK diagnostics.
// The library defaults to slog.DiscardHandler so it writes nothing to
// stdout or stderr without explicit caller wiring; this matters
// especially for MCP usage where stdout carries JSONRPC and stray
// writes would corrupt the channel.
// Pass any *slog.Logger the host application has configured; the SDK
// emits structured fields and does not assume any particular handler.
func WithLogger(l *slog.Logger) ClientOption {
	return func(c *clientConfig) error {
		if l == nil {
			return fmt.Errorf("logger cannot be nil")
		}

		c.logger = l
		return nil
	}
}

// WithStore injects a custom local persistence Store.
// An injected store takes precedence over CQ_LOCAL_DATABASE_URL,
// CQ_LOCAL_DB_PATH, WithLocalDBPath, and the default path.
// The Client calls Close on the injected store when the Client is closed.
func WithStore(s Store) ClientOption {
	return func(c *clientConfig) error {
		if s == nil {
			return fmt.Errorf("store cannot be nil")
		}

		c.store = s
		return nil
	}
}

// WithTimeout sets the maximum duration of a client operation. It is an upper
// bound: when the caller's context has an earlier deadline, that deadline wins.
func WithTimeout(d time.Duration) ClientOption {
	return func(c *clientConfig) error {
		if d <= 0 {
			return fmt.Errorf("timeout must be positive, got %v", d)
		}

		c.timeout = d
		return nil
	}
}

// defaultConfig returns a clientConfig populated with compile-time defaults.
func defaultConfig() clientConfig {
	return clientConfig{
		timeout: DefaultTimeout(),
	}
}

// defaultLocalDBPath returns the platform-appropriate default database path, respecting XDG_DATA_HOME.
func defaultLocalDBPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine home directory for default DB path: %w", err)
	}

	var dataHome string
	if xdg := os.Getenv(env.XDGDataHome); xdg != "" && filepath.IsAbs(xdg) {
		dataHome = xdg
	} else {
		dataHome = filepath.Join(home, ".local", "share")
	}

	return filepath.Join(dataHome, "cq", "local.db"), nil
}

// expandHome replaces a leading ~ in path with the user's home directory.
func expandHome(path string) (string, error) {
	if len(path) == 0 || path[0] != '~' {
		return path, nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("expanding home directory: %w", err)
	}

	return filepath.Join(home, path[1:]), nil
}

// resolveConfig builds a clientConfig from defaults, env vars, and options.
// Precedence: defaults < env vars < options.
func resolveConfig(opts ...ClientOption) (*clientConfig, error) {
	cfg := defaultConfig()

	if v := os.Getenv(env.Addr); v != "" {
		cfg.addr = v
	}

	if v := os.Getenv(env.APIKey); v != "" {
		cfg.apiKey = v
	}

	if v := os.Getenv(env.LocalDatabaseURL); v != "" {
		cfg.localDBURL = v
	}

	if v := os.Getenv(env.LocalDBPath); v != "" {
		expanded, err := expandHome(v)
		if err != nil {
			return nil, err
		}

		cfg.localDBPath = expanded
	}

	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(&cfg); err != nil {
			return nil, fmt.Errorf("applying option: %w", err)
		}
	}

	if cfg.localDBPath == "" {
		path, err := defaultLocalDBPath()
		if err != nil {
			return nil, err
		}

		cfg.localDBPath = path
	}

	if cfg.logger != nil {
		cfg.connectionOpts = append(cfg.connectionOpts, node.WithLogger(cfg.logger))
	}

	connection, err := node.NewConnectionPolicy(cfg.connectionOpts...)
	if err != nil {
		return nil, err
	}

	cfg.connection = connection

	return &cfg, nil
}
