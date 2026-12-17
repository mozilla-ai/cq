package cmd

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/node"
)

// refusedWithoutOptIn is a destination the rule refuses unless something opts in,
// so what the policy permits for it is what the flag and the environment decided.
const refusedWithoutOptIn = "http://node.example.com"

func TestNewNodeConfig_DefaultsToRefusing(t *testing.T) {
	testSetup(t)

	nodeCfg, err := newNodeConfig()
	require.NoError(t, err)
	require.ErrorIs(t, nodeCfg.connection.CheckURL(refusedWithoutOptIn), node.ErrInsecureConnection)
}

func TestNewNodeConfig_FlagOptsIn(t *testing.T) {
	testSetup(t)
	setFlag(t, &flagInsecureConnection, true)

	nodeCfg, err := newNodeConfig()
	require.NoError(t, err)
	require.NoError(t, nodeCfg.connection.CheckURL(refusedWithoutOptIn))
}

// A command that has to contact a node needs one named, and the zero value names none.
func TestRequireNodeConfig_ErrorsWhenNoNodeIsNamed(t *testing.T) {
	testSetup(t)

	_, err := requireNodeConfig()
	require.ErrorIs(t, err, errNoNodeConfigured)
}

func TestRequireNodeConfig_ReturnsTheNamedNode(t *testing.T) {
	testSetup(t)
	setFlag(t, &flagAddr, "https://node.example.com")

	nodeCfg, err := requireNodeConfig()
	require.NoError(t, err)
	require.Equal(t, "https://node.example.com", nodeCfg.addr.String())
}

// An address the parser cannot judge is refused rather than treated as naming no node.
func TestNewNodeConfig_RejectsAnUnreadableAddr(t *testing.T) {
	testSetup(t)
	setFlag(t, &flagAddr, "node.example.com")

	_, err := newNodeConfig()
	require.Error(t, err)
}
