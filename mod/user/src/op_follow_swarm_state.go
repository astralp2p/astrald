package user

import (
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// presentWait bounds the read of the membership a caller presents in
// user.follow_swarm_state.
// why: the introducer sends its membership right after the query opens; a
// caller that sends nothing must not hold the handler.
const presentWait = 5 * time.Second

type opFollowSwarmStateArgs struct {
	Follow     bool
	Membership bool
	In         string
	Out        string
}

// OpFollowSwarmState authorizes the caller under SeeSwarm, then streams the
// IDs of the SwarmState entries, terminated by EOS. A hosted app, which
// SeeSwarm refuses for the whole swarm, gets only the entries it may see, each
// authorized with its ID, and EOS when it may see none; an answer that entered
// before its request follows the request (appStream). With follow, the ID of
// each entry added later follows the EOS until the caller closes the stream.
// With membership, the caller sends its own membership first, which the op
// adds to SwarmState before it authorizes (admitPresentedMembership).
//
// why the wait for ready first: SeeSwarm needs the active contract and the
// store needs its files, which Run loads before ready; a follower that asks
// right after a start is served instead of refused.
//
// Design: https://wiki.satforge.dev/doc/sync-swarmstate-between-members-by-pulling-what-is-missing-Pj9gdsrdC0
func (mod *Module) OpFollowSwarmState(ctx *astral.Context, q *routing.IncomingQuery, args opFollowSwarmStateArgs) (err error) {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if err := mod.waitReady(ctx); err != nil {
		return err
	}
	if args.Membership {
		if err := mod.admitPresentedMembership(ctx, ch, q.Caller()); err != nil {
			return ch.Send(astral.Err(err))
		}
	}
	// why per entry only for a hosted app: the user and the members are
	// authorized once per stream, and an app, which sees only the entries that
	// concern it, once per entry.
	// why a refusal for any other caller: a member refuses a puller until it
	// learns its membership, and the puller reads the refusal to retry
	// (shouldReopen), where an eos would end its pull with the set unread.
	whole := mod.Auth.Authorize(ctx, &user.SeeSwarmAction{Action: auth.NewAction(q.Caller())})
	if !whole && !swarmstate.IsHostedApp(mod.swarmState, mod.Identity(), q.Caller()) {
		return ch.Send(auth.ErrNotPermitted)
	}

	ctx, cancel := ctx.WithCancel()
	defer cancel()

	// why: a follow stream has no end of its own, so it ends when the caller
	// closes the channel.
	go func() {
		for {
			if _, err := ch.Receive(); err != nil {
				cancel()
				return
			}
		}
	}()

	app := &appStream{mod: mod, caller: q.Caller(), waiting: map[astral.ObjectID][]*astral.ObjectID{}}
	for id := range mod.swarmState.Scan(ctx, args.Follow) {
		ids := []*astral.ObjectID{id}
		if id != nil && !whole {
			ids = app.visible(ctx, id)
		}
		for _, id := range ids {
			if id == nil {
				err = ch.Send(&astral.EOS{})
			} else {
				err = ch.Send(id)
			}
			if err != nil {
				return err
			}
		}
	}

	// why: Scan stops early only when ctx ends, and an EOS then would mark a
	// cut snapshot as whole.
	if err = ctx.Err(); err != nil {
		return err
	}
	return ch.Send(&astral.EOS{})
}

// appStream is the follow stream of a hosted app, which SeeSwarm authorizes
// one entry at a time.
type appStream struct {
	mod    *Module
	caller *astral.Identity
	// waiting holds, by the ID of the request they name, the answers refused
	// while the set lacked that request.
	waiting map[astral.ObjectID][]*astral.ObjectID
}

// visible returns the IDs to stream for the entry id: id when the caller may
// see it, then each answer waiting on id that the caller may see now.
//
// why waiting: an answer enters on its issuer's membership, so it can enter
// before the request it names, and the app may see it only once the request
// is in. The request's ID comes later in the stream, so the answer is
// authorized again then.
// why Has before Authorize: a request the set lacks at the check is in no
// snapshot taken before it, so its ID still comes later in the stream.
func (s *appStream) visible(ctx *astral.Context, id *astral.ObjectID) (ids []*astral.ObjectID) {
	req := answeredRequest(s.mod.swarmState, id)
	early := req != nil && !s.mod.swarmState.Has(req)
	if s.allowed(ctx, id) {
		ids = append(ids, id)
	} else if early {
		s.waiting[*req] = append(s.waiting[*req], id)
	}
	for _, answer := range s.waiting[*id] {
		if s.allowed(ctx, answer) {
			ids = append(ids, answer)
		}
	}
	delete(s.waiting, *id)
	return ids
}

func (s *appStream) allowed(ctx *astral.Context, id *astral.ObjectID) bool {
	return s.mod.Auth.Authorize(ctx, &user.SeeSwarmAction{Action: auth.NewAction(s.caller), EntryID: id})
}

// answeredRequest returns the RequestID of the entry id when it is an
// Approval or a Decline, and nil otherwise.
func answeredRequest(set swarmstate.View, id *astral.ObjectID) *astral.ObjectID {
	obj, _ := set.Get(id)
	switch e := obj.(type) {
	case *user.SignedApproval:
		if !e.IsNil() {
			return e.RequestID
		}
	case *user.SignedDecline:
		if !e.IsNil() {
			return e.RequestID
		}
	}
	return nil
}

// admitPresentedMembership reads the membership caller presents first in
// user.follow_swarm_state and adds it to SwarmState when it is a membership of
// caller. The store admits it by its signatures and its anchor, the user key,
// as every entry, so a membership of another swarm stays out, and SeeSwarm
// then refuses caller.
//
// why: SeeSwarm admits a member only by the membership this node holds, and
// two members that no member links hold none of each other's
// (user.introduce). The membership arrives in a read that caller makes, the
// way user.carry_join sends the carrier's first, so no contract is pushed.
// why the caller's own membership alone: it proves the caller for this one
// read, and any other contract proves nothing for it.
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
