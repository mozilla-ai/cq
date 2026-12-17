package cmd

import (
	"github.com/mozilla-ai/cq/sdk/go/node"
)

// nodeConfig states which node a command acts on and whether a credential may reach it.
//
// NOTE: It is built from the persistent flags, so a command builds one while it runs rather than while it registers.
type nodeConfig struct {
	// addr is the node named by --addr or the environment. The zero value names none.
	addr node.Addr

	// connection decides whether a credential may cross a connection to the node.
	connection node.ConnectionPolicy
}

// newNodeConfig creates a nodeConfig from the persistent flags.
// The returned value names no node when no address was given.
func newNodeConfig() (nodeConfig, error) {
	var (
		addr node.Addr
		err  error
	)

	if flagAddr != "" {
		if addr, err = node.ParseAddr(flagAddr); err != nil {
			return nodeConfig{}, err
		}
	}

	connection, err := newConnectionPolicy()
	if err != nil {
		return nodeConfig{}, err
	}

	return nodeConfig{addr: addr, connection: connection}, nil
}

// newConnectionPolicy creates the policy stated by the persistent flags.
func newConnectionPolicy() (node.ConnectionPolicy, error) {
	// The flag only ever allows plain HTTP, so it is passed when present and the default applies otherwise.
	var opts []node.ConnectionOption
	if flagInsecureConnection {
		opts = append(opts, node.WithInsecureConnection(true))
	}

	return node.NewConnectionPolicy(opts...)
}

// requireNodeConfig returns the configuration for a command that has to contact a node,
// erroring when neither the flag nor the environment names one.
func requireNodeConfig() (nodeConfig, error) {
	c, err := newNodeConfig()
	if err != nil {
		return nodeConfig{}, err
	}

	if !c.addr.IsValid() {
		return nodeConfig{}, errNoNodeConfigured
	}

	return c, nil
}
