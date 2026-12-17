package node

import "errors"

// ErrInsecureConnection indicates a request would have crossed an unencrypted connection to a host on the network.
//
// NOTE: It reports a configuration a caller must act on, not a transient failure,
// so a request it refuses is not retried and is not reported as an unreachable node.
var ErrInsecureConnection = errors.New("refusing to use an unencrypted connection")
