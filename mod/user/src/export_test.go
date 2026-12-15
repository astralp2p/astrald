package user

import (
	"slices"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// SwarmFilesForTest returns the files of the SwarmState of the node, in its own VFS.
func (mod *Module) SwarmFilesForTest() swarmstate.Files {
	return swarmFiles{node: mod.node, repos: mod.Objects, kinds: mod.kinds.swarm.Names()}
}

// SwarmStoreForTest returns the SwarmState of the node.
func (mod *Module) SwarmStoreForTest() *swarmstate.Store {
	return mod.swarmState
}

// SwarmIDsForTest returns the IDs of the entries of store, in insertion order.
func SwarmIDsForTest(store *swarmstate.Store) []*astral.ObjectID {
	var ids []*astral.ObjectID
	store.Each(func(id *astral.ObjectID, _ astral.Object) bool {
		ids = append(ids, id)
		return true
	})
	return ids
}

// AbsenceWindowForTest is absenceWindow for the node tests.
const AbsenceWindowForTest = absenceWindow

// JoinWaitForTest is joinWait for the node tests.
const JoinWaitForTest = joinWait

// ObserveSwarmReadsForTest calls seen with the entry IDs of each read the
// puller of the node makes (readSwarmStateOf), before the read.
// note: it replaces a field the pulls read, so a test calls it before the
// node claims, while no pull runs.
func (mod *Module) ObserveSwarmReadsForTest(seen func(peer *astral.Identity, ids []*astral.ObjectID)) {
	read := mod.swarmPuller.Read
	mod.swarmPuller.Read = func(ctx *astral.Context, peer *astral.Identity, refs []*user.SwarmStateRef, got func(astral.Object)) error {
		ids := make([]*astral.ObjectID, len(refs))
		for i, ref := range refs {
			ids[i] = ref.ID
		}
		seen(peer, ids)
		return read(ctx, peer, refs, got)
	}
}

// ObserveSwarmEntriesForTest calls seen with each entry a read of the puller
// of the node hands it, before the puller adds it.
// note: it replaces a field the pulls read, so a test calls it before the
// node claims, while no pull runs.
func (mod *Module) ObserveSwarmEntriesForTest(seen func(peer *astral.Identity, entry astral.Object)) {
	read := mod.swarmPuller.Read
	mod.swarmPuller.Read = func(ctx *astral.Context, peer *astral.Identity, refs []*user.SwarmStateRef, got func(astral.Object)) error {
		return read(ctx, peer, refs, func(entry astral.Object) {
			seen(peer, entry)
			got(entry)
		})
	}
}

// ListSwarmRefsForTest makes each follow of peer by the puller of the node
// list refs first, as a lying peer would, then the refs peer lists. The
// puller reads their files from peer as it reads every other ref.
// note: it replaces a field the pulls read, so a test calls it before the
// node claims, while no pull runs.
func (mod *Module) ListSwarmRefsForTest(peer *astral.Identity, refs ...*user.SwarmStateRef) {
	follow := mod.swarmPuller.Follow
	mod.swarmPuller.Follow = func(ctx *astral.Context, p *astral.Identity) (<-chan *user.SwarmStateRef, *error) {
		listed, errp := follow(ctx, p)
		if !p.IsEqual(peer) {
			return listed, errp
		}
		out := make(chan *user.SwarmStateRef)
		go func() {
			defer close(out)
			// why: the error of the stream is set only once listed closes.
			defer func() {
				for range listed {
				}
			}()
			for _, ref := range refs {
				if sig.Send(ctx, out, ref) != nil {
					return
				}
			}
			for next := range listed {
				if sig.Send(ctx, out, next) != nil {
					return
				}
			}
		}()
		return out, errp
	}
}

// FeedSwarmPullerForTest makes peer serve entry to the puller of the node, as
// a lying peer would: each follow of peer lists the ref of entry first, and
// each read of peer that asks for its ID gets entry before the answers of
// peer.
// note: it replaces fields the pulls read, so a test calls it before the node
// claims, while no pull runs.
func (mod *Module) FeedSwarmPullerForTest(peer *astral.Identity, entry astral.Object) error {
	id, err := astral.ResolveObjectID(entry)
	if err != nil {
		return err
	}
	mod.ListSwarmRefsForTest(peer, &user.SwarmStateRef{Kind: entry.ObjectType(), ID: id})
	read := mod.swarmPuller.Read
	mod.swarmPuller.Read = func(ctx *astral.Context, p *astral.Identity, refs []*user.SwarmStateRef, got func(astral.Object)) error {
		if p.IsEqual(peer) && slices.ContainsFunc(refs, func(r *user.SwarmStateRef) bool { return id.IsEqual(r.ID) }) {
			got(entry)
		}
		return read(ctx, p, refs, got)
	}
	return nil
}

// ExchangeMembershipForTest sends the active contract of the node to peer and
// adds the membership peer answers to SwarmState (exchangeMembership), as
// user.introduce does before its follow.
func (mod *Module) ExchangeMembershipForTest(ctx *astral.Context, peer *astral.Identity) error {
	return mod.exchangeMembership(ctx, peer, mod.ActiveContract())
}
