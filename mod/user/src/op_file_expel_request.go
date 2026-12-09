package user

import (
	"fmt"
	"io"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/dir"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// maxOpenExpelRequests caps the open expel requests this node files.
//
// why: every entry this node files stays in the set of every member, so the
// filer rate-limits what it files (decision 2026-11-25).
// note: an expired or fulfilled request stays in the set and counts toward no
// cap.
const maxOpenExpelRequests = 16

type opFileExpelRequestArgs struct {
	Identity string `query:"required"`
	Out      string
}

// OpFileExpelRequest files in SwarmState a request, signed by this node, to
// expel the named node, and waits for its outcome. It sends the request's
// entry ID, then every answer to it, an Approval or a Decline, while the
// caller stays connected. It ends with the Expulsion that answers the request
// and EOS, or with ErrRequestExpired. A call for a node this node has an open
// request for re-attaches to that request.
//
// why: no named action guards this op. The caller is this node or its
// manager, as for a claim (mayClaim), and SwarmState admits the request only
// while this node is a member. The user alone approves it
// (ApproveExpelAction).
// why no network origin: the request carries this node's signature, so a
// remote caller relaying as this node could otherwise file one.
// why the wait ends with the connection: nobody else reads its outcome, and a
// caller that calls again re-attaches to the same request.
//
// Design: https://wiki.satforge.dev/doc/expel-through-swarmstate-12-Wlm9X7JYrI
func (mod *Module) OpFileExpelRequest(ctx *astral.Context, q *routing.IncomingQuery, args opFileExpelRequestArgs) error {
	conn := q.AcceptRaw()
	ch := channel.New(conn, channel.WithOutputFormat(args.Out))
	defer ch.Close()

	switch {
	case q.Origin() == astral.OriginNetwork:
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	case !mod.mayClaim(q.Caller()):
		return ch.Send(auth.ErrNotPermitted)
	}
	if err := mod.waitReady(ctx); err != nil {
		return err
	}
	if mod.ActiveContract() == nil {
		return ch.Send(user.ErrNoActiveContract)
	}

	subject, err := mod.Dir.ResolveIdentity(args.Identity)
	switch {
	case err != nil:
		return ch.Send(dir.ErrUnknownIdentity)
	case subject.IsZero():
		return ch.Send(astral.ErrZeroIdentity)
	case subject.IsEqual(mod.Identity()):
		return ch.Send(astral.Err(usermod.ErrExpelSwarmUser))
	}

	id, err := mod.openExpelRequest(ctx, subject)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if err := ch.Send(id); err != nil {
		return err
	}
	return mod.awaitExpelRequest(ctx, conn, ch, id)
}

// awaitExpelRequest waits on the expel request id while the caller stays
// connected, and sends ch every answer to it, then the Expulsion that answers
// it and EOS, or ErrRequestExpired.
func (mod *Module) awaitExpelRequest(ctx *astral.Context, conn io.ReadWriteCloser, ch *channel.Channel, id *astral.ObjectID) error {
	// why: the caller sends nothing more, and only the conn tells the wait
	// that nobody waits for its outcome.
	waitCtx, stop := routing.UntilDisconnect(ctx, conn)
	defer stop()

	// note: a send fails only when the caller left, which ends waitCtx.
	e, err := mod.SwarmAwait(waitCtx, id, func(answer astral.Object) { _ = ch.Send(answer) })
	switch {
	case waitCtx.Err() != nil:
		// note: nil when the caller left, ctx.Err() when the node stops.
		return ctx.Err()
	case err != nil:
		return ch.Send(astral.Err(err))
	}
	if err := ch.Send(e); err != nil {
		return err
	}
	return ch.Send(&astral.EOS{})
}

// openExpelRequest returns the entry ID of the open expel request this node
// filed for subject, else files a new one unless the cap refuses it.
//
// why reuse: a caller calls again after a disconnect or a restart, and a
// request filed per call would only grow the set.
// why the lock: the lookup and the filing are one step, so two calls for one
// subject file one request, and the cap holds for calls at once.
func (mod *Module) openExpelRequest(ctx *astral.Context, subject *astral.Identity) (*astral.ObjectID, error) {
	mod.expelRequestMu.Lock()
	defer mod.expelRequestMu.Unlock()

	filer := mod.node.Identity()
	var found *astral.ObjectID
	open := 0
	swarmstate.EachRequest(mod.swarmState, time.Now(), func(id *astral.ObjectID, status user.RequestStatus, obj astral.Object) bool {
		r, ok := obj.(*user.SignedExpelRequest)
		if !ok || status != user.RequestOpen || !r.FiledBy.IsEqual(filer) {
			return true
		}
		open++
		if r.Subject.IsEqual(subject) {
			found = id
		}
		return true
	})

	switch {
	case found != nil:
		return found, nil
	case open >= maxOpenExpelRequests:
		return nil, usermod.ErrTooManyExpelRequests
	}
	return mod.fileExpelRequest(ctx, subject)
}

// fileExpelRequest files a request, signed by this node, to expel subject,
// and returns its entry ID. It is filed now and open for user.RequestTimeout.
func (mod *Module) fileExpelRequest(ctx *astral.Context, subject *astral.Identity) (*astral.ObjectID, error) {
	r := user.NewExpelRequest(mod.node.Identity(), subject)
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(r.FiledBy), r)
	if err != nil {
		return nil, fmt.Errorf("sign the expel request: %w", err)
	}

	id, err := mod.swarmState.Add(ctx, &user.SignedExpelRequest{ExpelRequest: r, FiledBySig: sig})
	if err != nil {
		return nil, fmt.Errorf("file the expel request: %w", err)
	}
	return id, nil
}
