package mcpserver

import (
	"os"
	"strings"
	"testing"
)

// TestMain clears cq's own environment variables before the tests run,
// so a developer's shell cannot change what they assert.
// Clearing by prefix covers a variable added later.
func TestMain(m *testing.M) {
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")

		if strings.HasPrefix(name, "CQ_") {
			_ = os.Unsetenv(name)
		}
	}

	os.Exit(m.Run())
}
