package user

import (
	"fmt"
	"io"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// why: every entry this node files stays in every member's set.
const maxOpenExpelRequests = 16

type opFileExpelRequestArgs struct {
	Identity string `query:"required"`
	Out      string
}

// OpFileExpelRequest files a request, signed by this node, to expel the named
// node, and streams its answers until the Expulsion or ErrRequestExpired.
// Design: https://wiki.satforge.dev/doc/expel-through-swarmstate-12-Wlm9X7JYrI
func (mod *Module) OpFileExpelRequest(ctx *astral.Context, q *routing.IncomingQuery, args opFileExpelRequestArgs) error {
	conn := q.AcceptRaw()
	ch := channel.New(conn, channel.WithOutputFormat(args.Out))
	defer ch.Close()

	// why: the request carries this node's signature, so a remote caller relaying as this node could file one.
	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}
	if err := mod.waitReady(ctx); err != nil {
		return err
	}
	if mod.ActiveContract() == nil {
		return ch.Send(userapi.ErrNoActiveContract)
	}

	subject, err := mod.resolveNode(args.Identity)
	switch {
	case err != nil:
		return ch.Send(astral.Err(err))
	case subject.IsEqual(mod.Identity()):
		return ch.Send(astral.Err(usermod.ErrExpelSwarmUser))
	case !mod.Auth.Authorize(ctx, &userapi.FileExpelRequestAction{Check: auth.NewCheck(q.Caller()), SubjectID: subject}):
		return ch.Send(auth.ErrNotPermitted)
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

func (mod *Module) awaitExpelRequest(ctx *astral.Context, conn io.ReadWriteCloser, ch *channel.Channel, id *astral.ObjectID) error {
	waitCtx, stop := routing.UntilDisconnect(ctx, conn)
	defer stop()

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

// openExpelRequest returns the open expel request this node filed for
// subject, else files a new one unless the cap refuses it.
func (mod *Module) openExpelRequest(ctx *astral.Context, subject *astral.Identity) (*astral.ObjectID, error) {
	mod.expelRequestMu.Lock()
	defer mod.expelRequestMu.Unlock()

	filer := mod.node.Identity()
	var found *astral.ObjectID
	open := 0
	mod.swarmState.EachRequest(time.Now(), func(id *astral.ObjectID, status userapi.RequestStatus, obj astral.Object) bool {
		r, ok := obj.(*userapi.SignedExpelRequest)
		if !ok || status != userapi.RequestOpen || !r.FiledBy.IsEqual(filer) {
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

func (mod *Module) fileExpelRequest(ctx *astral.Context, subject *astral.Identity) (*astral.ObjectID, error) {
	r := userapi.NewExpelRequest(mod.node.Identity(), subject)
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(r.FiledBy), r)
	if err != nil {
		return nil, fmt.Errorf("sign the expel request: %w", err)
	}

	id, err := mod.swarmState.Add(ctx, &userapi.SignedExpelRequest{ExpelRequest: r, FiledBySig: sig})
	if err != nil {
		return nil, fmt.Errorf("file the expel request: %w", err)
	}
	return id, nil
}
