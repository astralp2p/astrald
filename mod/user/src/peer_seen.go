package user

import (
	"slices"

	"github.com/astralp2p/astral-go/api/nearby"
)

// onPeerSeen wakes the link task of a swarm member that nearby verified and
// that is not linked. A node of the current user that is no member is ignored:
// it enters the swarm through a join. Other nodes are ignored.
// Spec: .ai/system/protocols/user/README.md
func (mod *Module) onPeerSeen(e *nearby.PeerSeen) {
	// why: nearby emits PeerSeen before this module is ready, and Run loads the
	// active contract and the bans before it closes ready.
	<-mod.ready

	swarmUser := mod.Identity()
	if swarmUser == nil || e == nil {
		return
	}

	switch {
	case e.UserID.IsZero() || !e.UserID.IsEqual(swarmUser):
		mod.log.Logv(2, "nearby peer %v is not a node of the user", e.NodeID)
	case e.NodeID.IsZero() || e.NodeID.IsEqual(mod.node.Identity()):
		mod.log.Logv(2, "nearby peer %v is this node", e.NodeID)
	case mod.isExpelled(swarmUser, e.NodeID):
		mod.log.Logv(2, "nearby peer %v is expelled", e.NodeID)
	case !slices.ContainsFunc(mod.LocalSwarm(), e.NodeID.IsEqual):
		mod.log.Logv(2, "nearby peer %v is not a swarm member", e.NodeID)
	default:
		mod.wakeLinkTask(e)
	}
}

// wakeLinkTask makes the link task of a swarm member seen nearby link now,
// unless the member is linked. A member without a link task gets one at the
// next pass of the reactor loop (observeSwarm), and a new task links at once.
func (mod *Module) wakeLinkTask(e *nearby.PeerSeen) {
	if mod.Nodes.IsLinked(e.NodeID) {
		mod.log.Logv(2, "nearby peer %v is a linked sibling", e.NodeID)
		return
	}

	mod.log.Log("sibling %v is nearby at %v, linking now", e.NodeID, e.SourceIP)
	if !mod.wakeSibling(e.NodeID) {
		mod.reactors.poke()
	}
}
