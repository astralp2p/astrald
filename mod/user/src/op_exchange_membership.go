package user

import (
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

// presentWait bounds the read of the membership a caller presents in
// user.exchange_membership.
// why: the introducer sends its membership right after the query opens; a
// caller that sends nothing must not hold the handler.
const presentWait = 5 * time.Second

type opExchangeMembershipArgs struct {
	In  string
	Out string
}

// OpExchangeMembership reads the caller's Membership, adds it to SwarmState
// (admitPresentedMembership), authorizes the caller under SeeSwarm and answers
// this node's Membership, the active contract.
// Spec: .ai/system/protocols/user/ops/user.exchange_membership.md
//
// why a network op: two members that no member links hold none of each
// other's Membership, so each refuses the other's follow; each admits the
// other's through Add, as every entry (operator, 2026-12-14).
// why the wait for ready first: SeeSwarm needs the active contract and the
// store needs its files, which Run loads before ready, as in
// OpFollowSwarmState.
func (mod *Module) OpExchangeMembership(ctx *astral.Context, q *routing.IncomingQuery, args opExchangeMembershipArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if err := mod.waitReady(ctx); err != nil {
		return err
	}
	if err := mod.admitPresentedMembership(ctx, ch, q.Caller()); err != nil {
		return ch.Send(astral.Err(err))
	}
	if !mod.Auth.Authorize(ctx, &user.SeeSwarmAction{Action: auth.NewAction(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}
	return ch.Send(mod.ActiveContract())
}

// admitPresentedMembership reads the membership caller presents first in
// user.exchange_membership and adds it to SwarmState when it is a membership
// of caller. The store admits it by its signatures and its anchor, the user
// key, as every entry, so a membership of another swarm stays out, and
// SeeSwarm then refuses caller.
//
// why: SeeSwarm admits a member only by the membership this node holds, and
// two members that no member links hold none of each other's
// (user.introduce). The membership arrives in a query that caller makes, the
// way user.carry_join sends the carrier's first, so no contract is pushed.
// why the caller's own membership alone: it proves the caller for this one
// exchange, and any other contract proves nothing for it.
// note: a node claimed again with the user's words presents a membership the
// user key signed, so it enters the swarm here as well as by a join; it holds
// the user key and can answer its own join anyway
// (TestIntroduceTakesInNodeClaimedAgainWithTheWords).
func (mod *Module) admitPresentedMembership(ctx *astral.Context, ch *channel.Channel, caller *astral.Identity) error {
	m, err := readPresented(ctx, ch)
	if err != nil {
		return err
	}
	if m.IsNil() || !m.Subject.IsEqual(caller) || !user.IsMembership(m.Contract) {
		return nil
	}
	if _, err := mod.swarmState.Add(ctx, m); err != nil {
		mod.log.Logv(1, "the swarm state refused the membership %v presented: %v", caller, err)
	}
	return nil
}

// readPresented reads the first object of ch, the membership a caller
// presents, and fails once presentWait passes with nothing read.
//
// why the read runs aside: a Switch that a context ends closes ch, and the
// refusal must still reach the caller; the op closes ch when it returns,
// which ends the read.
func readPresented(ctx *astral.Context, ch *channel.Channel) (*auth.SignedContract, error) {
	rctx, cancel := ctx.WithTimeout(presentWait)
	defer cancel()

	var m *auth.SignedContract
	read := make(chan error, 1)
	go func() { read <- ch.Switch(channel.Expect(&m), channel.FailOnEOF()) }()
	select {
	case err := <-read:
		return m, err
	case <-rctx.Done():
		return nil, fmt.Errorf("read the presented membership: %w", rctx.Err())
	}
}
