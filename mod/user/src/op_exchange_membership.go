package user

import (
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

// exchangeWait bounds the read of the caller's membership.
const exchangeWait = 5 * time.Second

type opExchangeMembershipArgs struct {
	In  string
	Out string
}

// OpExchangeMembership adds the caller's Membership (admitMembership), then
// answers this node's Membership to a caller SeeSwarm allows.
// Spec: .ai/system/protocols/user/ops/user.exchange_membership.md
func (mod *Module) OpExchangeMembership(ctx *astral.Context, q *routing.IncomingQuery, args opExchangeMembershipArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if err := mod.waitReady(ctx); err != nil {
		return err
	}

	rctx, cancel := ctx.WithTimeout(exchangeWait)
	defer cancel()

	var m *auth.SignedContract
	if err := ch.Switch(channel.Expect(&m), channel.FailOnEOF(), channel.WithContext(rctx)); err != nil {
		return err
	}
	mod.admitMembership(ctx, m, q.Caller())

	if !mod.Auth.Authorize(ctx, &user.SeeSwarmAction{Action: auth.NewAction(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}
	ac := mod.ActiveContract()
	if ac == nil {
		return ch.Send(user.ErrNoActiveContract)
	}
	return ch.Send(ac)
}

// admitMembership adds m to SwarmState when it is a Membership of subject; the
// store admits it as every entry.
func (mod *Module) admitMembership(ctx *astral.Context, m *auth.SignedContract, subject *astral.Identity) {
	if m.IsNil() || !m.Subject.IsEqual(subject) || !user.IsMembership(m.Contract) {
		return
	}
	if _, err := mod.swarmState.Add(ctx, m); err != nil {
		mod.log.Logv(1, "the swarm state refused the membership of %v: %v", subject, err)
	}
}
