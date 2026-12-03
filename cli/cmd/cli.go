package cmd

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/pflag"

	cq "github.com/mozilla-ai/cq/sdk/go"
	"github.com/mozilla-ai/cq/sdk/go/env"
)

const (
	// defaultCLITimeout is the CLI operation timeout when neither --timeout nor CQ_TIMEOUT is set.
	defaultCLITimeout = 30 * time.Second

	// jsonIndentSpaces is the number of spaces used for JSON indentation in CLI output.
	jsonIndentSpaces = 2
)

var (
	// flagAddr holds the resolved --addr persistent flag value.
	flagAddr string

	// flagAPIKey holds the resolved --api-key persistent flag value.
	flagAPIKey string

	// flagDBPath holds the resolved --db-path persistent flag value.
	flagDBPath string

	// flagInsecureConnection holds the resolved --insecure-connection persistent flag value.
	flagInsecureConnection bool

	// flagTimeout holds the resolved --timeout persistent flag value. A
	// non-positive value means "unset"; cliTimeout then falls back to
	// CQ_TIMEOUT and finally the default.
	flagTimeout time.Duration

	// persistentFlags holds the set InitFlags registered, so a command can tell a value the user typed from one
	// the environment supplied.
	persistentFlags *pflag.FlagSet

	// jsonIndent is the indent string for JSON output.
	jsonIndent = strings.Repeat(" ", jsonIndentSpaces)
)

// InitFlags registers persistent flags that apply to all subcommands.
func InitFlags(fs *pflag.FlagSet) {
	persistentFlags = fs

	fs.StringVar(&flagAddr, "addr", os.Getenv(env.Addr), "Remote API address (env: "+env.Addr+")")
	fs.StringVar(&flagAPIKey, "api-key", "", "API key for remote authentication (env: "+env.APIKey+")")
	fs.StringVar(&flagDBPath, "db-path", os.Getenv(env.LocalDBPath), "Local database path (env: "+env.LocalDBPath+")")
	fs.BoolVar(
		&flagInsecureConnection,
		"insecure-connection",
		false,
		"Send credentials over plain http to a host on the network (env: "+env.InsecureConnection+")",
	)
	fs.DurationVar(
		&flagTimeout,
		"timeout",
		0,
		"CLI operation timeout, e.g. 30s (env: "+env.Timeout+", default "+defaultCLITimeout.String()+")",
	)
}

// cliTimeout resolves the CLI operation timeout with precedence: the --timeout
// flag, then the CQ_TIMEOUT env var, then the default.
func cliTimeout() (time.Duration, error) {
	if flagTimeout > 0 {
		return flagTimeout, nil
	}

	if v := os.Getenv(env.Timeout); v != "" {
		return parseTimeoutEnv(v)
	}

	return defaultCLITimeout, nil
}

// cliContext returns a context with the CLI timeout applied.
func cliContext() (context.Context, context.CancelFunc, error) {
	timeout, err := cliTimeout()
	if err != nil {
		return nil, nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)

	return ctx, cancel, nil
}

// configDir resolves the CLI's config and credential directory.
//
// Resolution order, highest priority first:
//  1. CQ_CONFIG_DIR (explicit override)
//  2. XDG_CONFIG_HOME/cq, only if XDG_CONFIG_HOME is an absolute path
//     (per the XDG Base Directory specification)
//  3. $HOME/.config/cq
func configDir() (string, error) {
	if dir := os.Getenv(env.ConfigDir); dir != "" {
		return dir, nil
	}

	if xdg := os.Getenv(env.XDGConfigHome); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "cq"), nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolving home directory: %w", err)
	}

	return filepath.Join(home, ".config", "cq"), nil
}

// flagTyped reports whether the user gave name on the command line, rather than leaving it at its default.
//
// NOTE: It reports false until InitFlags has registered the set, which is the state the package tests run in.
func flagTyped(name string) bool {
	return persistentFlags != nil && persistentFlags.Changed(name)
}

// newCLIClient creates a new SDK client using the persistent flag values.
func newCLIClient() (*cq.Client, error) {
	timeout, err := cliTimeout()
	if err != nil {
		return nil, err
	}

	nodeCfg, err := newNodeConfig()
	if err != nil {
		return nil, err
	}

	opts := []cq.ClientOption{cq.WithTimeout(timeout)}
	if nodeCfg.addr.IsValid() {
		opts = append(opts, cq.WithAddr(nodeCfg.addr.String()))
	}

	apiKey := flagAPIKey // pragma: allowlist secret
	if apiKey == "" {
		apiKey = os.Getenv(env.APIKey)
	}

	if apiKey != "" {
		opts = append(opts, cq.WithAPIKey(apiKey))
	}

	// The SDK reads the environment itself, so only the flag is forwarded.
	if flagInsecureConnection {
		opts = append(opts, cq.WithInsecureConnection())
	}

	if flagDBPath != "" {
		opts = append(opts, cq.WithLocalDBPath(flagDBPath))
	}

	c, err := cq.NewClient(opts...)
	if err != nil {
		return nil, fmt.Errorf("creating client: %w", err)
	}

	return c, nil
}

// parseTimeoutEnv reads a CQ_TIMEOUT value given as whole seconds (30) or as a duration (30s).
func parseTimeoutEnv(v string) (time.Duration, error) {
	invalid := fmt.Errorf("%s must be a positive duration (30s) or whole seconds (30), got %s", env.Timeout, v)

	if secs, err := strconv.Atoi(v); err == nil {
		if secs <= 0 || time.Duration(secs) > math.MaxInt64/time.Second {
			return 0, invalid
		}

		return time.Duration(secs) * time.Second, nil
	}

	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, invalid
	}

	return d, nil
}
