package user

import (
	"errors"
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
	"github.com/astralp2p/astrald/mod/user/src/swarmsync"
)

// The swarm retries wait on one backoff that doubles from swarmRetryFirst up
// to swarmRetryMax (nextSwarmRetry): the reopen of a follow of a peer's
// SwarmState that ends while the peer stays linked (followPeer), the load of
// the set at start (loadSwarmFiles), the reopen of the watch on the files of
// the set (watchSwarmState), their rescan (rescanSwarmState) and the pull of a
// new member's alias (pullAlias).
// note: provisional values, like the ones of the services swarm carry.
const (
	swarmRetryFirst = time.Second
	swarmRetryMax   = time.Minute
)

// maxSwarmRefusals is how many refusals in a row, by a node this node does not
// know as a member, end the reopening of a follow.
const maxSwarmRefusals = 3

// swarmRescanWait is the wait between a report of a changed file and the
// rescan, so the changes of a burst share one.
const swarmRescanWait = time.Second

// nextSwarmRetry returns the wait of the swarm retry that follows a wait of
// delay.
func nextSwarmRetry(delay time.Duration) time.Duration {
	return min(2*delay, swarmRetryMax)
}

// swarmChanged reports that the SwarmState of node may have grown. For this
// node it wakes the rescan of the files of the set (rescanSwarmState); for a
// peer it follows the peer's set (followPeer). One run per node goes at a time,
// and reports during a run fold into one rerun after it.
//
// why one function: every trigger and the watch of the files call it, so each
// report runs the same.
// note: a report while a follow is open adds nothing, since the stream already
// carries the peer's new entries; its rerun reopens the follow once the stream
// ends.
func (mod *Module) swarmChanged(node *astral.Identity) {
	if node.IsEqual(mod.node.Identity()) {
		sig.Notify(mod.swarmFilesChanged)
		return
	}
	mod.swarmGate.Run(node, func() {
		// why: links come up before this module is ready, and Run loads the set
		// and sets the context of the sync before it closes ready.
		<-mod.ready
		mod.followPeer(node)
	})
}

// watchSwarmState reports a change of this node's SwarmState for each change of
// its files, until ctx ends. A watch that ends reopens after the swarm retry
// backoff, which starts anew after a watch that lost a folder or stayed open
// longer than swarmRetryMax.
//
// why: the watch is needed only for files changed outside Add; a peer's entries
// arrive over its follow stream.
// why the report before each reopen: a node on which no watch opens still finds
// the files.
func (mod *Module) watchSwarmState(ctx *astral.Context) {
	changed := func() { mod.swarmChanged(mod.node.Identity()) }
	delay := swarmRetryFirst
	for {
		opened := mod.now()
		err := mod.watchSwarmFiles(ctx, changed)
		if ctx.Err() != nil {
			return
		}
		mod.log.Logv(1, "the watch of the swarm state files ended: %v", err)
		if errors.Is(err, errSwarmWatchLost) || mod.now().Sub(opened) > swarmRetryMax {
			delay = swarmRetryFirst
		}

		select {
		case <-ctx.Done():
			return
		case <-mod.after(delay):
		}
		delay = nextSwarmRetry(delay)
		changed()
	}
}

// rescanSwarmState indexes the files of the set written outside Add and writes
// back the removed ones, swarmRescanWait after each report of this node, until
// ctx ends. A failed rescan runs again after the swarm retry backoff.
//
// why the retry: a failed read or write-back changes no file, so no event
// reports it.
// why a report ends the wait for a retry: one file that keeps failing must not
// delay the others.
func (mod *Module) rescanSwarmState(ctx *astral.Context) {
	var retry <-chan time.Time
	delay := swarmRetryFirst
	for {
		select {
		case <-ctx.Done():
			return
		case <-mod.swarmFilesChanged:
		case <-retry:
		}
		select {
		case <-ctx.Done():
			return
		case <-mod.after(swarmRescanWait):
		}

		err := mod.swarmState.Rescan(ctx)
		if err == nil || ctx.Err() != nil {
			retry, delay = nil, swarmRetryFirst
			continue
		}
		mod.log.Error("rescan the swarm state: %v", err)
		retry, delay = mod.after(delay), nextSwarmRetry(delay)
	}
}

// followPeer keeps a follow of the SwarmState of peer open while shouldFollow
// holds, and adds the entries this node lacks.
//
// why the reset: a follow that stayed open longer than swarmRetryMax was
// healthy, so its end starts the backoff anew.
func (mod *Module) followPeer(peer *astral.Identity) {
	delay, refusals := swarmRetryFirst, 0
	for mod.shouldFollow(peer) {
		opened := mod.now()
		err := mod.swarmPuller.Pull(mod.ctx, peer)
		if refusals++; !errors.Is(err, auth.ErrNotPermitted) {
			refusals = 0
		}
		if !mod.shouldReopen(peer, err, refusals) {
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

// shouldReopen reports whether a follow of peer that ended with err reopens
// after the peer refused the last refusals follows.
//
// why a refusal by a node that is not a member reopens maxSwarmRefusals-1 times:
// a member this node does not know yet refuses until it learns the membership of
// this node. A linked node of another swarm refuses every time; the next link-up
// or member join asks it again.
// why a member's refusal reopens: a member refuses until it learns the
// membership of this node, which no event here reports.
// why a rejected query reopens: the router rejects with a code for a next hop
// it cannot reach and for a remote timeout too, and the backoff keeps a peer
// that rejects every follow to one query a minute.
// why not on a full store: the set only grows, so every later entry fails too.
func (mod *Module) shouldReopen(peer *astral.Identity, err error, refusals int) bool {
	switch {
	case errors.Is(err, auth.ErrNotPermitted) && refusals >= maxSwarmRefusals && !mod.IsSwarmMember(peer):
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
		Follow: mod.followSwarmState,
		Read:   mod.readSwarmEntry,
		Now:    mod.now,
		After:  mod.after,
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

// followSwarmState follows the SwarmState of peer (user.follow_swarm_state) as
// this node.
// note: the context identity must be the node too, or the link relays for the
// caller (core/router_adapter.go).
func (mod *Module) followSwarmState(ctx *astral.Context, peer *astral.Identity) (<-chan *user.SwarmStateRef, *error) {
	self := mod.node.Identity()
	return userClient.New(peer, core.NewClientAs(mod.node, self)).FollowSwarmState(ctx.WithIdentity(self), true)
}

// readSwarmEntry reads the entry ref names from peer
// (user.read_swarm_state_entry) as this node.
func (mod *Module) readSwarmEntry(ctx *astral.Context, peer *astral.Identity, ref *user.SwarmStateRef) (astral.Object, error) {
	self := mod.node.Identity()
	entry, err := userClient.New(peer, core.NewClientAs(mod.node, self)).ReadSwarmStateEntry(ctx.WithIdentity(self), ref.ID)
	if err != nil {
		return nil, err
	}
	return checkEntry(ref, entry)
}

// checkEntry returns entry when it is the one ref names. An entry of a type
// with no blueprint wraps swarmsync.ErrRejected.
// why the ID first: another object under an ID must not get that ID rejected.
func checkEntry(ref *user.SwarmStateRef, entry astral.Object) (astral.Object, error) {
	id, err := astral.ResolveObjectID(entry)
	if err != nil || !id.IsEqual(ref.ID) {
		return nil, fmt.Errorf("the peer answered %v, not the entry %v", id, ref.ID)
	}
	if _, ok := entry.(*astral.UnparsedObject); ok {
		return nil, fmt.Errorf("%w: %w: %v", swarmsync.ErrRejected, astral.ErrBlueprintNotFound, entry.ObjectType())
	}
	return entry, nil
}
