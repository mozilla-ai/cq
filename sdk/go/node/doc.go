// Package node identifies the cq nodes a client can be pointed at.
//
// An Addr is a node address in normalized form,
// so two addresses naming the same node compare equal and either can be used as a map key.
// A ConnectionPolicy decides whether a credential may cross a connection,
// and refuses plain http to a host on the network unless an option opts in.
package node
