package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

type opFollowSwarmStateArgs struct {
	Follow bool
	In     string
	Out    string
}

// OpFollowSwarmState authorizes the caller under SeeSwarm, then streams a
// user.SwarmStateRef for each SwarmState entry, terminated by EOS. A hosted
// app, which SeeSwarm refuses for the whole swarm, gets only the entries it
// may see, each authorized with its ID, and EOS when it may see none; an
// answer that entered before its request follows the request (appStream).
// With follow, the ref of each entry added later follows the EOS until the
// caller closes the stream. The caller reads an entry with vfs.read of the
// ref's Path.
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
				err = ch.Send(refOf(mod.swarmState, id))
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

// refOf returns the ref of the entry id, which set holds.
func refOf(set swarmstate.View, id *astral.ObjectID) *user.SwarmStateRef {
	obj, _ := set.Get(id)
	return &user.SwarmStateRef{ID: id, Kind: astral.String8(obj.ObjectType())}
}
