package cmd

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mozilla-ai/cq/sdk/go/env"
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

// The spellings the variable accepts are the node package's own grammar, which both SDKs read.
// Here only the wiring is checked.
func TestNewNodeConfig_EnvOptsIn(t *testing.T) {
	testSetup(t)
	t.Setenv(env.InsecureConnection, "true")

	nodeCfg, err := newNodeConfig()
	require.NoError(t, err)
	require.NoError(t, nodeCfg.connection.CheckURL(refusedWithoutOptIn))
}

// The environment is read even when the flag opts in,
// so a malformed value is refused on every command rather than only on those omitting the flag.
func TestNewNodeConfig_RejectsAnUnreadableEnvValue(t *testing.T) {
	for _, tc := range []struct {
		name string
		flag bool
	}{
		{name: "without the flag", flag: false},
		{name: "with the flag", flag: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testSetup(t)
			setFlag(t, &flagInsecureConnection, tc.flag)
			t.Setenv(env.InsecureConnection, "yes-please")

			_, err := newNodeConfig()
			require.Error(t, err)
			require.Contains(t, err.Error(), env.InsecureConnection)
		})
	}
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

func TestOnlyNode(t *testing.T) {
	first := mustParseAddr(t, "https://first.example.com")
	second := mustParseAddr(t, "https://second.example.com")

	for _, tc := range []struct {
		name    string
		nodes   node.Addrs
		want    string
		wantErr string
	}{
		{name: "none holds credentials", nodes: nil, wantErr: "not signed in to any node"},
		{name: "one is the choice", nodes: node.Addrs{first}, want: first.String()},
		{
			name:    "several name the candidates",
			nodes:   node.Addrs{first, second},
			wantErr: "credentials are held for several nodes",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := onlyNode(tc.nodes)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)

				return
			}

			require.NoError(t, err)
			require.Equal(t, tc.want, got.String())
		})
	}
}
