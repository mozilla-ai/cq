package cmd

import (
	"fmt"

	"github.com/mozilla-ai/cq/sdk/go/env"
	"github.com/mozilla-ai/cq/sdk/go/node"

	"github.com/mozilla-ai/cq/cli/internal/credstore"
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

// newNodeConfig returns what the persistent flags and the environment state about the node a command acts on.
// The returned value names no node when neither says which one.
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

	var opts []node.ConnectionOption
	if flagInsecureConnection {
		opts = append(opts, node.WithInsecureConnection())
	}

	// The policy is built even when the flag decides, so a malformed environment value is still reported.
	connection, err := node.NewConnectionPolicy(opts...)
	if err != nil {
		return nodeConfig{}, err
	}

	// A value the user typed decides, as it does for every other flag here,
	// so --insecure-connection=false tightens an environment that opted in.
	// A value the user typed decides, as it does for every other flag here,
	// so --insecure-connection=false tightens an environment that opted in.
	if flagTyped("insecure-connection") && !flagInsecureConnection {
		connection = node.ConnectionPolicy{}
	}

	return nodeConfig{addr: addr, connection: connection}, nil
}

// onlyNode returns the single node to act on, naming the candidates when the choice is not determined.
func onlyNode(nodes node.Addrs) (node.Addr, error) {
	switch len(nodes) {
	case 0:
		// No address named one and none holds credentials, so naming an address would not help.
		return node.Addr{}, errNotSignedIn
	case 1:
		return nodes[0], nil
	default:
		return node.Addr{}, fmt.Errorf(
			"credentials are held for several nodes, so name one with --addr or %s. Signed in to: %s",
			env.Addr,
			nodes,
		)
	}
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

// listed returns the nodes a command reports on: the named one, or every node sessions holds.
func (c nodeConfig) listed(sessions credstore.Sessions) node.Addrs {
	if c.addr.IsValid() {
		return node.Addrs{c.addr}
	}

	return sessions.Nodes()
}

// nodesIn returns the nodes a command acts on: the named one, or every node store holds credentials for.
func (c nodeConfig) nodesIn(store credstore.Store) (node.Addrs, error) {
	if c.addr.IsValid() {
		return node.Addrs{c.addr}, nil
	}

	sessions, err := store.Load()
	if err != nil {
		return nil, fmt.Errorf("loading credentials: %w", err)
	}

	return sessions.Nodes(), nil
}
