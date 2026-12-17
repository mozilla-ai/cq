package install

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/mozilla-ai/cq/sdk/go/env"
)

// BinaryPath returns the absolute path to write into a host's MCP config so
// the host can spawn `cq mcp` regardless of its PATH at launch time.
//
// NOTE: the path is intentionally NOT symlink-resolved. On Homebrew the
// resolved path points into a versioned Cellar directory that moves on
// upgrade; the stable invocation path survives upgrades. Verify on
// Homebrew and Scoop when changing this.
func BinaryPath() (string, error) {
	if override := os.Getenv(env.InstallBinary); override != "" {
		if !filepath.IsAbs(override) {
			return "", fmt.Errorf("%s must be an absolute path: %s", env.InstallBinary, override)
		}
		return override, nil
	}
	return os.Executable()
}
