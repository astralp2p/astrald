package user

import (
	"github.com/astralp2p/astral-go/api/events"
	"github.com/astralp2p/astral-go/api/nearby"
	nodesapi "github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
	"github.com/astralp2p/astrald/mod/objects"
)

var _ objects.Receiver = &Module{}

// ReceiveObject accepts one pushed object: the Expulsion that names this node
// as its subject, which it adds to SwarmState. A pushed contract is not
// accepted; a contract reaches a node through SwarmState alone.
// It also handles the local events: follows the SwarmState of the peer of a
// LinkCreatedEvent (onLinkCreated), forgets a peer a LinkClosedEvent leaves
// without a link, follows the SwarmState of the node of a SwarmMemberJoined
// and pulls its endpoints and alias, wakes the link task of a swarm member a
// nearby PeerSeen names (onPeerSeen), and wakes the link task of a sibling
// named by an EndpointsUpdatedEvent.
// Every object is checked before any effect; a rejected object is not accepted.
func (mod *Module) ReceiveObject(drop objects.Drop) error {
	switch o := drop.Object().(type) {
	case *user.SignedExpulsion:
		if mod.receiveExpulsion(o) == nil {
			drop.Accept(true)
		}
	case *events.Event:
		// why: an event reports this node's own state, so an event sent by another node is forged.
		if !drop.SenderID().IsEqual(mod.node.Identity()) {
			return nil
		}

		switch e := o.Data.(type) {
		case *nodesapi.LinkCreatedEvent:
			mod.onLinkCreated(e.RemoteIdentity)
		case *nodesapi.LinkClosedEvent:
			mod.forgetUnlinkedPeer(e.RemoteIdentity)
		case *user.SwarmMemberJoined:
			// why: a member learned while linked gets no link-up of its own.
			mod.swarmChanged(e.NodeID)
			// why: the pulls query the peers, which must not hold up the receivers.
			if !e.NodeID.IsEqual(mod.node.Identity()) {
				mod.pulls.start(func() { mod.pullMemberEndpoints(e.NodeID) })
				mod.pulls.start(func() { mod.pullAlias(e.NodeID) })
			}
		case *nearby.PeerSeen:
			// why: onPeerSeen waits for the module to be ready, which must not hold up the receivers.
			go mod.onPeerSeen(e)
		case *nodesapi.EndpointsUpdatedEvent:
			mod.wakeSibling(e.Identity)
		}
	}

	return nil
}

// onLinkCreated records peer in linkedPeers and follows its SwarmState. A
// voided node also gets the ban that voids it.
// why every link, not only the first: a report while a follow is open folds
// into a rerun, which reopens the follow over the new link once the stream of
// the old one ends.
func (mod *Module) onLinkCreated(peer *astral.Identity) {
	mod.linkedPeers.Replace(peer.String(), peer)
	mod.swarmChanged(peer)
	// why: a voided node is not followed, and the ban that voids it is the
	// only thing it still needs from this node; a node that was offline when
	// the ban entered SwarmState gets it here.
	if ban := mod.banVoiding(peer); ban != nil {
		mod.pushExpulsion(ban, peer)
	}
}

// pullMemberEndpoints pulls the endpoints of node, a member the swarm has just
// gained. A linked node answers for itself, and the refresh forwards the
// first-hand notice to the linked siblings. Any other node is asked of the
// linked members in turn until one holds endpoints of it, and its link task
// then links at once.
//
// why the members: SwarmState names no sender to ask, as a pushed contract did.
// why the context before each call: the module's stop waits for this pull
// (pullGroup), so a pull of a stopping module calls nothing more.
func (mod *Module) pullMemberEndpoints(node *astral.Identity) {
	if mod.ctx.Err() != nil {
		return
	}
	if mod.Nodes.IsLinked(node) {
		mod.Nodes.RefreshMemberEndpoints(node)
		return
	}

	self := mod.node.Identity()
	for _, member := range mod.LocalSwarm() {
		if mod.ctx.Err() != nil {
			return
		}
		if member.IsEqual(self) || !mod.Nodes.IsLinked(member) {
			continue
		}

		ctx, cancel := mod.ctx.WithTimeout(nodesmod.EndpointsPullTimeout)
		added, err := mod.Nodes.UpdateNodeEndpoints(ctx, member, node)
		cancel()

		switch {
		case err != nil:
			mod.log.Errorv(1, "pulling endpoints of %v from %v: %v", node, member, err)
		case added > 0:
			mod.wakeSibling(node)
			return
		}
	}
}
