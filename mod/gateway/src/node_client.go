package gateway

import (
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astrald/core"
)

// nodeClient returns a client that routes through this node as this node.
//
// why not astrald.Default(): the default client is the client of one node of
// the process (core.Node.Run), and a module of another node must not route
// through it.
func (mod *Module) nodeClient() *astrald.Client {
	return core.NewClientAs(mod.node, mod.node.Identity())
}
