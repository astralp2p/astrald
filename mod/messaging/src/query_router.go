package messaging

import (
	"io"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
)

// RouteQuery answers a delivery or a receipt addressed to a mailbox this node
// hosts. Which callers a participant answers is asked of auth, never decided here.
func (mod *Module) RouteQuery(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	path, _ := query.Parse(q.QueryString.String())

	// why every other path is a miss: hosting a mailbox claims no other query to it.
	if path != messaging.MethodMessage && path != messaging.MethodReceipt {
		return query.RouteNotFound()
	}

	// why before hosting: past a link the far node cannot tell this query from a send, so only this node refuses it.
	if !fromSendPath(q) {
		origin := astral.OriginLocal
		switch {
		case q.IsMCP():
			origin = astral.OriginMCP
		case fromRemoteHTTP(q):
			// why: the refusal names the origin the client carries, not local.
			origin = astral.OriginNetwork
		}
		return query.Accept(q, w, func(conn astral.Conn) {
			defer conn.Close()
			ch := channel.New(conn)
			// why the request is read first: the caller writes it before it reads
			// the answer, and an unread write into this conn never returns.
			_, _ = ch.Receive()
			_ = ch.Send(astral.NewErrOriginNotAllowed(origin))
		})
	}

	// why hosting first: every other target must fall through to the other routers without reaching an authority.
	if !mod.hosts(q.Target) {
		return query.RouteNotFound()
	}

	// why a receipt skips the authority: the outbox row is the permission, granted per side.
	if path == messaging.MethodReceipt {
		return mod.acceptReceipt(q, w)
	}

	// why the actor is the target and not the caller: taking a message is this participant's act.
	//
	// why an answer and not a route miss: an accepted delivery answered messaging.ErrNotAdmitted tells a sender a refusal from an absence.
	admitted := mod.Auth.Authorize(ctx, &messaging.ReceiveMessageAction{
		Check:  auth.NewCheck(q.Target),
		FromID: q.Caller,
	})

	return mod.acceptMessage(q, w, admitted)
}
