package install

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/env"
)

func TestBinaryPathHonorsOverride(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "cq")
	t.Setenv(env.InstallBinary, abs)
	got, err := BinaryPath()
	require.NoError(t, err)
	require.Equal(t, abs, got)
}

func TestBinaryPathIsAbsolute(t *testing.T) {
	t.Setenv(env.InstallBinary, "")
	got, err := BinaryPath()
	require.NoError(t, err)
	require.True(t, filepath.IsAbs(got))
}

func TestBinaryPathRejectsRelativeOverride(t *testing.T) {
	t.Setenv(env.InstallBinary, "relative/cq")
	_, err := BinaryPath()
	require.Error(t, err)
}
