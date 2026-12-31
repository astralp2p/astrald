package shell

import (
	"io"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
)

func (mod *Module) RouteQuery(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	if !q.Target.IsEqual(mod.node.Identity()) {
		return query.RouteNotFound()
	}

	// why the network origin is not refused here: a link query reaching another
	// module's op is ordinary inter-node traffic, and this router is the only
	// mount point it has. Admission to shell.shell is guarded at that op
	// instead, where it bounds one op rather than every scope.
	return mod.scopes.RouteQuery(ctx, q, w)
}
