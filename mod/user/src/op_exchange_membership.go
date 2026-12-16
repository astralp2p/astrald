package user

import (
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

// exchangeWait bounds the read of the membership the caller of
// user.exchange_membership sends.
// why: a caller that sends nothing must not hold the handler.
const exchangeWait = 5 * time.Second

type opExchangeMembershipArgs struct {
	In  string
	Out string
}

// OpExchangeMembership reads the caller's Membership and adds it to SwarmState
// (admitMembership), then authorizes the caller under SeeSwarm and answers
// this node's Membership. A caller that is no member once its Membership is
// added gets auth.ErrNotPermitted.
// Spec: .ai/system/protocols/user/ops/user.exchange_membership.md
//
// why: SeeSwarm admits a member only by the Membership this node holds, and
// two members that no member links hold none of each other's, so each would
// refuse the other's follow. user.introduce runs the exchange; no contract is
// pushed.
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

// admitMembership adds m to SwarmState when it is a Membership of subject. The
// store admits it by its signatures and its anchor, the user key, as every
// entry, so a Membership of another swarm stays out.
//
// why the subject's own Membership alone: it proves the subject, and any
// other contract proves nothing for it.
// note: a node claimed again with the user's words holds a Membership the user
// key signed, so it enters the swarm here as well as by a join; it holds the
// user key and can answer its own join anyway
// (TestIntroduceTakesInNodeClaimedAgainWithTheWords).
func (mod *Module) admitMembership(ctx *astral.Context, m *auth.SignedContract, subject *astral.Identity) {
	if m.IsNil() || !m.Subject.IsEqual(subject) || !user.IsMembership(m.Contract) {
		return
	}
	if _, err := mod.swarmState.Add(ctx, m); err != nil {
		mod.log.Logv(1, "the swarm state refused the membership of %v: %v", subject, err)
	}
}
