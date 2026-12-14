package user

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
	"github.com/astralp2p/astrald/mod/user/src/swarmsync"
)

// The swarm retries wait on one backoff that doubles from swarmRetryFirst up
// to swarmRetryMax (nextSwarmRetry): the reopen of a follow of a peer's
// SwarmState that ends while the peer stays linked (followPeer), the load of
// the set at start (loadSwarmFiles) and the pull of a new member's alias
// (pullAlias).
// note: provisional values, like the ones of the services swarm carry.
const (
	swarmRetryFirst = time.Second
	swarmRetryMax   = time.Minute
)

// nextSwarmRetry returns the wait of the swarm retry that follows a wait of
// delay.
func nextSwarmRetry(delay time.Duration) time.Duration {
	return min(2*delay, swarmRetryMax)
}

// swarmChanged reports that the SwarmState of node may have grown. For this
// node it rescans the files of the set; for a peer it follows the peer's set
// (followPeer). One run per node goes at a time, and reports during a run
// fold into one rerun after it.
//
// why one function: every trigger and watcher calls it, so vfs.watch can
// replace the poll without changing what a report runs.
// note: a report while a follow is open adds nothing, since the stream already
// carries the peer's new entries; its rerun reopens the follow once the stream
// ends.
func (mod *Module) swarmChanged(node *astral.Identity) {
	mod.swarmGate.Run(node, func() {
		// why: links come up before this module is ready, and Run loads the set
		// and sets the context of the sync before it closes ready.
		<-mod.ready

		if node.IsEqual(mod.node.Identity()) {
			mod.rescanSwarmState()
			return
		}
		mod.followPeer(node)
	})
}

// pollSwarmState reports a change of this node's SwarmState every jittered
// swarmsync.PollInterval until ctx ends.
//
// why: the poll only catches files written outside Add; a peer's entries
// arrive over its follow stream.
func (mod *Module) pollSwarmState(ctx *astral.Context) {
	swarmsync.Poll(ctx, mod.after, func() { mod.swarmChanged(mod.node.Identity()) })
}

// rescanSwarmState indexes the files of the set written outside Add.
func (mod *Module) rescanSwarmState() {
	if err := mod.swarmState.Rescan(mod.ctx); err != nil {
		mod.log.Error("rescan the swarm state: %v", err)
	}
}

// followPeer keeps a follow of the SwarmState of peer open while shouldFollow
// holds, and adds the entries this node lacks.
//
// why the reset: a follow that stayed open longer than swarmRetryMax was
// healthy, so its end starts the backoff anew.
func (mod *Module) followPeer(peer *astral.Identity) {
	delay := swarmRetryFirst
	for mod.shouldFollow(peer) {
		opened := mod.now()
		if !mod.shouldReopen(peer, mod.swarmPuller.Pull(mod.ctx, peer)) {
			return
		}
		if mod.now().Sub(opened) > swarmRetryMax {
			delay = swarmRetryFirst
		}

		select {
		case <-mod.ctx.Done():
			return
		case <-mod.after(delay):
		}
		delay = nextSwarmRetry(delay)
	}
}

// shouldFollow reports whether this node follows the SwarmState of peer: it
// has a user, and peer is linked and not banned.
//
// why any linked peer and not only the members: a node that has just claimed
// knows no member yet. The peer's SeeSwarm check refuses a caller that is not
// a member, and admission by anchor keeps out every entry that rests on neither
// the user nor a member.
func (mod *Module) shouldFollow(peer *astral.Identity) bool {
	return mod.ActiveContract() != nil && mod.Nodes.IsLinked(peer) && !mod.isBanned(peer)
}

// shouldReopen reports whether a follow of peer that ended with err reopens.
//
// why not after a refusal by a node that is not a member: a linked node of
// another swarm would be asked again on every backoff; the next link-up or
// member join asks it again.
// why a member's refusal reopens: a member refuses until it learns the
// membership of this node, which no event here reports.
// why a rejected query reopens: the router rejects with a code for a next hop
// it cannot reach and for a remote timeout too, and the backoff keeps a peer
// that rejects every follow to one query a minute.
// why not on a full store: the set only grows, so every later entry fails too.
func (mod *Module) shouldReopen(peer *astral.Identity, err error) bool {
	switch {
	case errors.Is(err, auth.ErrNotPermitted) && !mod.IsSwarmMember(peer):
		mod.log.Logv(1, "%v refused to share its swarm state: %v", peer, err)
		return false
	case errors.Is(err, swarmstate.ErrFull):
		mod.log.Error("stopped following the swarm state of %v: %v", peer, err)
		return false
	}

	mod.log.Logv(2, "the swarm state follow of %v ended: %v", peer, err)
	return mod.shouldFollow(peer)
}

// followLinkedPeers reports every peer in linkedPeers to swarmChanged.
// note: a peer whose link-up arrived after its link close stays in
// linkedPeers; its report ends at shouldFollow.
func (mod *Module) followLinkedPeers() {
	for _, peer := range mod.linkedPeers.Values() {
		mod.swarmChanged(peer)
	}
}

// forgetUnlinkedPeer drops peer from linkedPeers once it has no link.
// why IsLinked and not the link count of the event: events arrive out of
// order, so the close of an old link can arrive after the link-up of a new one.
func (mod *Module) forgetUnlinkedPeer(peer *astral.Identity) {
	if !mod.Nodes.IsLinked(peer) {
		mod.linkedPeers.Delete(peer.String())
	}
}

// newSwarmPuller returns the Puller that copies the entries of peers into
// store, over user.follow_swarm_state and user.read_swarm_state_entry.
func (mod *Module) newSwarmPuller(store *swarmstate.Store) *swarmsync.Puller {
	return &swarmsync.Puller{
		Has: store.Has,
		Add: func(ctx *astral.Context, obj astral.Object) error {
			_, err := store.Add(ctx, obj)
			return pullError(err)
		},
		Head:   store.Head,
		Follow: mod.followSwarmStateOf,
		Read:   mod.readSwarmStateOf,
		Now:    mod.now,
	}
}

// pullError marks an admission refusal of the store for the Puller.
func pullError(err error) error {
	switch {
	case errors.Is(err, swarmstate.ErrNotYet):
		return fmt.Errorf("%w: %w", swarmsync.ErrNotYet, err)
	case errors.Is(err, swarmstate.ErrRejected):
		return fmt.Errorf("%w: %w", swarmsync.ErrRejected, err)
	}
	return err
}

// followSwarmStateOf follows the SwarmState of peer (user.follow_swarm_state)
// as this node.
// note: the context identity must be the node too, or the link relays for the
// caller (core/router_adapter.go).
func (mod *Module) followSwarmStateOf(ctx *astral.Context, peer *astral.Identity) (<-chan *user.SwarmStateRef, *error) {
	client := userClient.New(peer, core.NewClientAs(mod.node, mod.node.Identity()))
	return client.FollowSwarmState(ctx.WithIdentity(mod.node.Identity()), true)
}

// presentMembership reads the SwarmState of peer (user.follow_swarm_state with
// membership) as this node, and sends m, the membership of this node, first.
// It returns nil once peer serves the read; peer serves it only to a member
// whose membership it holds.
// It returns peer's refusal when peer refuses the read.
//
// note: the read stops at the first name or EOS, because followPeer pulls the
// set.
// todo: move the call into userClient once astral-go has a FollowSwarmState
// that presents a membership.
func (mod *Module) presentMembership(ctx *astral.Context, peer *astral.Identity, m *auth.SignedContract) error {
	self := mod.node.Identity()
	ch, err := core.NewClientAs(mod.node, self).WithTarget(peer).QueryChannel(
		ctx.WithIdentity(self), user.OpFollowSwarmState, query.Args{"membership": true})
	if err != nil {
		return err
	}
	defer ch.Close()

	if err := ch.Send(m); err != nil {
		return err
	}
	return ch.Switch(
		func(*astral.String16) error { return channel.ErrBreak },
		channel.BreakOnEOS,
		channel.PassErrors,
		channel.FailOnEOF(),
		channel.WithContext(ctx),
	)
}

// readSwarmStateOf reads the entries of refs from peer as this node
// (readSwarmStateEntries). An entry the peer answers with an error is
// skipped.
func (mod *Module) readSwarmStateOf(ctx *astral.Context, peer *astral.Identity, refs []*user.SwarmStateRef, got func(astral.Object)) error {
	ids := make([]*astral.ObjectID, len(refs))
	for i, ref := range refs {
		ids[i] = ref.ID
	}
	return mod.readSwarmStateEntries(ctx, peer, ids, func(entry astral.Object, err error) {
		if err == nil {
			got(entry)
		}
	})
}

// readSwarmStateEntries reads the entries of ids from peer over
// user.read_swarm_state_entry as this node, in one batch: the IDs, then eos.
// got runs once for each answer, in the order of ids: with the entry, or with
// the error peer answered for that ID. An entry of a type with no blueprint
// here arrives as an *astral.UnparsedObject. A stream peer ends before its eos
// returns the last error it answered, such as a refusal, or
// io.ErrUnexpectedEOF.
//
// why IDs and not refs: the op reads entries by ID alone.
// note: the context identity must be the node too, or the link relays for the
// caller (core/router_adapter.go).
// todo: removed by child 6 stage 1 (bundle D), with the op.
func (mod *Module) readSwarmStateEntries(ctx *astral.Context, peer *astral.Identity, ids []*astral.ObjectID, got func(entry astral.Object, err error)) error {
	self := mod.node.Identity()
	ctx = ctx.WithIdentity(self)
	ch, err := core.NewClientAs(mod.node, self).WithTarget(peer).QueryChannel(
		ctx, opReadSwarmStateEntry, nil, channel.AllowUnparsed(true))
	if err != nil {
		return err
	}
	defer ch.Close()

	// why: the peer answers an ID before it reads the next one, so a reader
	// that sent every ID before reading would stall on an unbuffered
	// transport, such as an in-process pipe.
	go func() {
		for _, id := range ids {
			if ch.Send(id) != nil {
				return
			}
		}
		_ = ch.Send(&astral.EOS{})
	}()

	var last error
	var sawEOS bool
	err = ch.Switch(
		func(e astral.Error) error {
			last = e
			got(nil, e)
			return nil
		},
		func(entry astral.Object) error {
			got(entry, nil)
			return nil
		},
		channel.MarkEOS(&sawEOS),
		channel.WithContext(ctx),
	)
	switch {
	// why ctx first: WithContext ends the read by closing the channel, which
	// Switch reads as a clean end.
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		return err
	case sawEOS:
		return nil
	case last != nil:
		return last
	}
	return io.ErrUnexpectedEOF
}
