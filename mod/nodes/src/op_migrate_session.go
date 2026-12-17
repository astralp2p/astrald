package nodes

import (
	"github.com/astralp2p/astral-go/api/auth"
	nodesapi "github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
)

type opMigrateSessionArgs struct {
	SessionID astral.Nonce `query:"required"`
	LinkID    astral.Nonce `query:"required"`
	Start     astral.Bool
	Out       string
}

// OpMigrateSession moves an open session onto another link. With Start set it drives
// the migration directly; otherwise it acts as the responder, exchanging ready/switched/
// resume/done signals with the initiator. Validates session and link state before starting.
func (mod *Module) OpMigrateSession(ctx *astral.Context, q *routing.IncomingQuery, args opMigrateSessionArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out))
	defer ch.Close()

	// why: the responder path is what the node across a session's link calls on
	// this node to keep connectivity; Start is this node's own self-call and
	// stays network administration.
	var action auth.ActionObject = &nodesapi.ConnectAction{Action: auth.NewAction(q.Caller())}
	if args.Start {
		action = &auth.AdminNetworkAction{Action: auth.NewAction(q.Caller())}
	}
	if !mod.Auth.Authorize(ctx, action) {
		return ch.Send(auth.ErrNotPermitted)
	}

	session, ok := mod.getSession(args.SessionID)
	if !ok {
		return ch.Send(astral.Err(nodesmod.ErrSessionNotFound))
	}
	link := mod.getSessionLink(session.Nonce)
	if link == nil {
		return ch.Send(astral.Err(nodesmod.ErrLinkNotFound))
	}
	// why: ConnectAction admits every swarm node; the responder runs only for the node across
	// the session's link.
	if !bool(args.Start) && !q.Caller().IsEqual(link.mux.RemoteIdentity()) {
		return ch.Send(auth.ErrNotPermitted)
	}

	if !session.IsOpen() {
		return ch.Send(astral.Err(nodesmod.ErrInvalidSessionState))
	}

	targetLink := mod.getLinkByID(args.LinkID)
	if targetLink == nil {
		return ch.Send(astral.Err(nodesmod.ErrLinkNotFound))
	}

	if link.id == targetLink.id {
		return ch.Send(astral.Err(nodesmod.ErrSessionAlreadyOnLink))
	}

	if args.Start {
		mod.log.Log("migrate session %v to link %v (manual)", args.SessionID, args.LinkID)
		migrateCtx, cancel := ctx.WithTimeout(migrateSessionTimeout)
		defer cancel()
		err := mod.migrateSession(migrateCtx, session, targetLink)
		if err != nil {
			return ch.Send(astral.Err(err))
		}

		return ch.Send(&astral.Ack{})
	}

	err := mod.acceptMigration(ctx, ch, session, targetLink)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	mod.log.Logv(1, "session %v migrated to link %v (responder)", session.Nonce, targetLink.id)
	return nil
}

// acceptMigration runs the responder side of the migration signal exchange over ch.
func (mod *Module) acceptMigration(ctx *astral.Context, ch *channel.Channel, session *session, targetLink *Link) error {
	migrator, err := mod.newSessionMigrator(session)
	if err != nil {
		return err
	}

	var peerBuffer astral.Uint32
	err = ch.Switch(nodesapi.ExpectMigrateSignal(nodesapi.MigrateSignalReady, &peerBuffer), channel.FailOnEOF())
	if err != nil {
		return err
	}

	migrator.SetPeerBuffer(int(peerBuffer))
	err = migrator.Begin(targetLink)
	if err != nil {
		return err
	}

	// note: submethod made for sake of defer (im thinking about other solution)
	migrateCtx, cancel := ctx.WithTimeout(migrateSessionTimeout)
	defer cancel()
	return mod.respondMigration(migrateCtx, ch, session, migrator)
}

func (mod *Module) respondMigration(ctx *astral.Context, ch *channel.Channel, session *session, migrator *SessionMigrator) (err error) {
	defer func() {
		if err != nil {
			session.Close()
		}
	}()

	err = migrator.SendMigrateFrame()
	if err != nil {
		return err
	}

	err = ch.Send(&nodesapi.MigrateSignal{Signal: nodesapi.MigrateSignalSwitched, Buffer: astral.Uint32(defaultBufferSize)})
	if err != nil {
		return err
	}

	err = migrator.WaitClosed(ctx)
	if err != nil {
		return err
	}

	err = ch.Switch(nodesapi.ExpectMigrateSignal(nodesapi.MigrateSignalResume, nil), channel.FailOnEOF())
	if err != nil {
		return err
	}

	err = migrator.Complete()
	if err != nil {
		return err
	}

	return ch.Send(&nodesapi.MigrateSignal{Signal: nodesapi.MigrateSignalDone})
}
