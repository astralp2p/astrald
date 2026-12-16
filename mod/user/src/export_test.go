package user

import (
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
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

// ObserveSwarmReadsForTest calls seen with the IDs of each
// user.read_swarm_state_entry call the puller of the node makes, before the
// call.
// note: it replaces a field the pulls read, so a test calls it before the
// node claims, while no pull runs.
func (mod *Module) ObserveSwarmReadsForTest(seen func(peer *astral.Identity, ids []*astral.ObjectID)) {
	read := mod.swarmPuller.Read
	mod.swarmPuller.Read = func(ctx *astral.Context, peer *astral.Identity, ids []*astral.ObjectID, got func(astral.Object)) error {
		seen(peer, ids)
		return read(ctx, peer, ids, got)
	}
}

// FeedSwarmPullerForTest makes peer serve entry to the puller of the node, as
// a lying peer would: each follow of peer lists the ID of entry first, and
// each read of peer that asks for that ID gets entry before the answers of
// peer.
// note: it replaces fields the pulls read, so a test calls it before the node
// claims, while no pull runs.
func (mod *Module) FeedSwarmPullerForTest(peer *astral.Identity, entry astral.Object) error {
	id, err := astral.ResolveObjectID(entry)
	if err != nil {
		return err
	}
	follow, read := mod.swarmPuller.Follow, mod.swarmPuller.Read
	mod.swarmPuller.Follow = func(ctx *astral.Context, p *astral.Identity) (<-chan *astral.ObjectID, *error) {
		ids, errp := follow(ctx, p)
		if !p.IsEqual(peer) {
			return ids, errp
		}
		out := make(chan *astral.ObjectID)
		go func() {
			defer close(out)
			// why: the error of the stream is set only once ids closes.
			defer func() {
				for range ids {
				}
			}()
			if sig.Send(ctx, out, id) != nil {
				return
			}
			for next := range ids {
				if sig.Send(ctx, out, next) != nil {
					return
				}
			}
		}()
		return out, errp
	}
	mod.swarmPuller.Read = func(ctx *astral.Context, p *astral.Identity, ids []*astral.ObjectID, got func(astral.Object)) error {
		if p.IsEqual(peer) && slices.ContainsFunc(ids, id.IsEqual) {
			got(entry)
		}
		return read(ctx, p, ids, got)
	}
	return nil
}

// setActive seeds the user and the active contract of mod, as a claim does.
//
// note: the tree.Value is unbound in tests, so Set updates its local cache and
// Identity() reads it back.
func setActive(mod *Module, swarmUser *astral.Identity, signed *auth.SignedContract) error {
	if err := mod.config.User.Set(nil, swarmUser); err != nil {
		return err
	}
	return mod.config.ActiveContract.Set(nil, signed)
}
