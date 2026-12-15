package user

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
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
// store, over user.follow_swarm_state and vfs.read.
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

// readSwarmStateOf reads the files of refs from the node VFS of peer
// (vfs.read, one file per query) as this node, one after another, and calls
// got with each entry it decodes. A file the peer refuses or lacks, or whose
// content does not decode, is skipped. It returns only the error of ctx.
//
// why a file and not an op answer: a member reads /swarmstate of a peer
// (AuthorizeMemberSwarmStateRead), and the puller admits every entry through
// its own Add, so a file is never trusted.
// note: the Puller computes the ID of each entry and drops one it did not
// ask for, so a file whose content is not its name is dropped there.
func (mod *Module) readSwarmStateOf(ctx *astral.Context, peer *astral.Identity, refs []*user.SwarmStateRef, got func(astral.Object)) error {
	for _, ref := range refs {
		data, err := mod.readPeerFile(ctx, peer, ref.Path())
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			mod.log.Logv(2, "read %v of %v: %v", ref.Path(), peer, err)
			continue
		}
		entry, err := decodeEntry(data)
		if err != nil {
			mod.log.Logv(2, "decode %v of %v: %v", ref.Path(), peer, err)
			continue
		}
		got(entry)
	}
	return nil
}

// readPeerFile returns the content of path in the node VFS of peer, read with
// vfs.read as this node and cut after swarmstate.MaxEntrySize+1 bytes.
// why the cut: the store admits no larger entry, so the rest of an oversized
// file is never read.
// note: the context identity must be the node too, or the link relays for the
// caller (core/router_adapter.go).
func (mod *Module) readPeerFile(ctx *astral.Context, peer *astral.Identity, path string) ([]byte, error) {
	self := mod.node.Identity()
	conn, err := core.NewClientAs(mod.node, self).WithTarget(peer).Query(ctx.WithIdentity(self), vfsapi.MethodRead,
		query.Args{"vfs": peer, "path": path, "limit": swarmstate.MaxEntrySize + 1})
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	data, err := io.ReadAll(io.LimitReader(conn, swarmstate.MaxEntrySize+1))
	// note: the in-memory connection wraps the end of the stream in a
	// net.OpError.
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return data, err
}

// decodeEntry decodes the canonical encoding of an entry. An entry of a type
// with no blueprint here comes back as an *astral.UnparsedObject, which keeps
// its ID.
//
// why: Add rejects it once, and the Puller never fetches it again.
func decodeEntry(data []byte) (astral.Object, error) {
	obj, _, err := astral.Decode(bytes.NewReader(data), astral.Canonical())
	if !errors.Is(err, astral.ErrBlueprintNotFound) {
		return obj, err
	}

	r := bytes.NewReader(data)
	typ, _, err := astral.CanonicalTypeDecoder(r)
	if err != nil {
		return nil, err
	}
	payload, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return astral.NewUnparsedObject(typ, payload), nil
}
