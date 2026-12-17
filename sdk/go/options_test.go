package cq

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/env"
)

// -- resolveConfig tests --

func TestDefaultConfig(t *testing.T) {
	t.Setenv(env.Addr, "")
	t.Setenv(env.APIKey, "")
	t.Setenv(env.LocalDBPath, "")

	cfg, err := resolveConfig()
	require.NoError(t, err)
	require.Empty(t, cfg.addr)
	require.Empty(t, cfg.apiKey)
	require.NotEmpty(t, cfg.localDBPath)
	require.Equal(t, DefaultTimeout(), cfg.timeout)
}

func TestConfigReadsEnvVars(t *testing.T) {
	t.Setenv(env.Addr, "http://localhost:8742")
	t.Setenv(env.APIKey, "test-key")
	t.Setenv(env.LocalDBPath, "/tmp/test.db")

	cfg, err := resolveConfig()
	require.NoError(t, err)
	require.Equal(t, "http://localhost:8742", cfg.addr)
	require.Equal(t, "test-key", cfg.apiKey)
	require.Equal(t, "/tmp/test.db", cfg.localDBPath)
}

func TestConfigExpandsTildeInEnvVar(t *testing.T) {
	t.Setenv(env.LocalDBPath, "~/cq/test.db")
	t.Setenv(env.Addr, "")
	t.Setenv(env.APIKey, "")

	cfg, err := resolveConfig()
	require.NoError(t, err)

	home, _ := os.UserHomeDir()
	require.Equal(t, filepath.Join(home, "cq/test.db"), cfg.localDBPath)
}

func TestOptionOverridesEnv(t *testing.T) {
	t.Setenv(env.Addr, "http://from-env:8742")

	cfg, err := resolveConfig(
		WithAddr("http://from-option:9999"),
		WithAPIKey("option-key"),
		WithLocalDBPath("/tmp/option.db"),
		WithTimeout(10*time.Second),
	)
	require.NoError(t, err)
	require.Equal(t, "http://from-option:9999", cfg.addr)
	require.Equal(t, "option-key", cfg.apiKey)
	require.Equal(t, "/tmp/option.db", cfg.localDBPath)
	require.Equal(t, 10*time.Second, cfg.timeout)
}

func TestWithTimeoutRejectsNonPositive(t *testing.T) {
	_, err := resolveConfig(WithTimeout(0))
	require.Error(t, err)
	require.Contains(t, err.Error(), "timeout must be positive")
}

func TestNilOptionIsSkipped(t *testing.T) {
	t.Setenv(env.Addr, "")
	t.Setenv(env.APIKey, "")
	t.Setenv(env.LocalDBPath, "")

	cfg, err := resolveConfig(nil, WithAddr("http://test:8742"), nil)
	require.NoError(t, err)
	require.Equal(t, "http://test:8742", cfg.addr)
}

// -- option validation tests --

func TestWithAddrRejectsEmpty(t *testing.T) {
	t.Parallel()
	_, err := resolveConfig(WithAddr(""))
	require.Error(t, err)
	require.Contains(t, err.Error(), "addr cannot be empty")
}

func TestWithAPIKeyRejectsEmpty(t *testing.T) {
	t.Parallel()
	_, err := resolveConfig(WithAPIKey(""))
	require.Error(t, err)
	require.Contains(t, err.Error(), "API key cannot be empty")
}

func TestWithLocalDBPathRejectsEmpty(t *testing.T) {
	t.Parallel()
	_, err := resolveConfig(WithLocalDBPath(""))
	require.Error(t, err)
	require.Contains(t, err.Error(), "local DB path cannot be empty")
}

func TestWithLoggerRejectsNil(t *testing.T) {
	t.Parallel()
	_, err := resolveConfig(WithLogger(nil))
	require.Error(t, err)
	require.Contains(t, err.Error(), "logger cannot be nil")
}

func TestWithLoggerStoresOnConfig(t *testing.T) {
	t.Parallel()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg, err := resolveConfig(WithLogger(logger))
	require.NoError(t, err)
	require.Same(t, logger, cfg.logger)
}

func TestWithLoggerReachesTheConnectionPolicy(t *testing.T) {
	t.Parallel()
	var records bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&records, nil))
	cfg, err := resolveConfig(WithLogger(logger), WithInsecureConnection(true))
	require.NoError(t, err)
	require.NoError(t, cfg.connection.CheckURL("http://node.example.com"))
	require.Contains(t, records.String(), "allowing an unencrypted connection")
}

// -- expandHome tests --

func TestExpandHome(t *testing.T) {
	t.Parallel()

	home, err := os.UserHomeDir()
	require.NoError(t, err)

	tc := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "tilde with slash", input: "~/foo/bar", expected: filepath.Join(home, "foo/bar")},
		{name: "tilde only", input: "~", expected: home},
		{name: "tilde db path", input: "~/cq/test.db", expected: filepath.Join(home, "cq/test.db")},
		{name: "absolute path", input: "/tmp/test.db", expected: "/tmp/test.db"},
		{name: "relative path", input: "relative/path", expected: "relative/path"},
		{name: "empty string", input: "", expected: ""},
	}

	for _, tc := range tc {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result, err := expandHome(tc.input)
			require.NoError(t, err)
			require.Equal(t, tc.expected, result)
		})
	}
}

// -- defaultLocalDBPath tests --

func TestDefaultLocalDBPathUsesXDG(t *testing.T) {
	t.Setenv(env.XDGDataHome, "/custom/xdg")
	t.Setenv("HOME", t.TempDir())

	path, err := defaultLocalDBPath()
	require.NoError(t, err)
	require.Equal(t, "/custom/xdg/cq/local.db", path)
}

func TestDefaultLocalDBPathIgnoresRelativeXDG(t *testing.T) {
	t.Setenv(env.XDGDataHome, "relative/path")

	path, err := defaultLocalDBPath()
	require.NoError(t, err)

	// Should fall back to home-based path, not use relative XDG.
	home, _ := os.UserHomeDir()
	require.Equal(t, filepath.Join(home, ".local", "share", "cq", "local.db"), path)
}

func TestDefaultLocalDBPathFallsBackToHome(t *testing.T) {
	t.Setenv(env.XDGDataHome, "")

	path, err := defaultLocalDBPath()
	require.NoError(t, err)

	home, _ := os.UserHomeDir()
	require.Equal(t, filepath.Join(home, ".local", "share", "cq", "local.db"), path)
}

func TestDefaultLocalDBPathNoLegacyNoXDG(t *testing.T) {
	t.Setenv(env.XDGDataHome, "")
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)

	path, err := defaultLocalDBPath()
	require.NoError(t, err)

	expected := filepath.Join(tmpHome, ".local", "share", "cq", "local.db")
	require.Equal(t, expected, path)
}

func TestResolvedLocalDBPath(t *testing.T) {
	t.Setenv(env.Addr, "")
	t.Setenv(env.APIKey, "")
	t.Setenv(env.LocalDBPath, "/explicit/path.db")

	path, err := ResolvedLocalDBPath()
	require.NoError(t, err)
	require.Equal(t, "/explicit/path.db", path)
}

func TestResolvedLocalDBPathWithOption(t *testing.T) {
	t.Setenv(env.LocalDBPath, "")
	t.Setenv(env.Addr, "")
	t.Setenv(env.APIKey, "")

	path, err := ResolvedLocalDBPath(WithLocalDBPath("/from/option.db"))
	require.NoError(t, err)
	require.Equal(t, "/from/option.db", path)
}
