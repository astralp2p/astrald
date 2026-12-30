package user

import (
	"sync/atomic"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// SwarmFilesForTest returns the files of the SwarmState of the node.
func (mod *Module) SwarmFilesForTest() swarmstate.Files {
	return mod.newSwarmFiles()
}

// OldSwarmFilesForTest returns the files of the folder of the default VFS that
// held SwarmState before it had a VFS of its own.
func (mod *Module) OldSwarmFilesForTest() swarmstate.Files {
	return mod.oldSwarmFiles()
}

// WatchSwarmFilesForTest opens a second watch on the files of the SwarmState of
// the node.
func (mod *Module) WatchSwarmFilesForTest(ctx *astral.Context, changed func()) error {
	return mod.watchSwarmFiles(ctx, changed)
}

// ErrSwarmWatchLostForTest ends a watch or a follow that may miss a change.
var ErrSwarmWatchLostForTest = errSwarmWatchLost

// FollowSwarmStateForTest opens a second follow of the SwarmState files of peer,
// of the kinds of the node and of the kind folders named more.
func (mod *Module) FollowSwarmStateForTest(ctx *astral.Context, peer *astral.Identity, out chan<- *user.SwarmStateRef, more ...string) error {
	f := mod.newSwarmFollower(peer)
	f.kinds = append(f.kinds, more...)
	return f.run(ctx, out)
}

// ErrTooManyFilesForTest ends a follow of a peer that lists too many files.
var ErrTooManyFilesForTest = errTooManyFiles

// ListSwarmFolderForTest lists the folder of kind of peer as a follow does that
// may still take room files.
func (mod *Module) ListSwarmFolderForTest(ctx *astral.Context, peer *astral.Identity, kind string, room int64) error {
	var count atomic.Int64
	count.Store(maxFollowFiles - room)
	_, err := mod.newSwarmFollower(peer).listFolder(ctx.WithIdentity(mod.node.Identity()), kind, &count)
	return err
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

// ObserveSwarmReadsForTest calls seen with the ID of each entry the puller of
// the node reads with vfs.read, before the read.
// note: it replaces a field the pulls read, so a test calls it before the
// node claims, while no pull runs.
func (mod *Module) ObserveSwarmReadsForTest(seen func(peer *astral.Identity, id *astral.ObjectID)) {
	read := mod.swarmPuller.Read
	mod.swarmPuller.Read = func(ctx *astral.Context, peer *astral.Identity, ref *user.SwarmStateRef) (astral.Object, error) {
		seen(peer, ref.ID)
		return read(ctx, peer, ref)
	}
}

// FeedSwarmPullerForTest makes peer serve entry to the puller of the node, as
// a lying peer would: each follow of peer lists the ref of entry first, and
// each read of peer of that ref gets entry.
// note: it replaces fields the pulls read, so a test calls it before the node
// claims, while no pull runs.
func (mod *Module) FeedSwarmPullerForTest(peer *astral.Identity, entry astral.Object) error {
	id, err := astral.ResolveObjectID(entry)
	if err != nil {
		return err
	}
	fed := &user.SwarmStateRef{ID: id, Kind: astral.String8(entry.ObjectType())}
	follow, read := mod.swarmPuller.Follow, mod.swarmPuller.Read
	mod.swarmPuller.Follow = func(ctx *astral.Context, p *astral.Identity) (<-chan *user.SwarmStateRef, *error) {
		refs, errp := follow(ctx, p)
		if !p.IsEqual(peer) {
			return refs, errp
		}
		out := make(chan *user.SwarmStateRef)
		go func() {
			defer close(out)
			// why: the error of the stream is set only once refs closes.
			defer func() {
				for range refs {
				}
			}()
			if sig.Send(ctx, out, fed) != nil {
				return
			}
			for next := range refs {
				if sig.Send(ctx, out, next) != nil {
					return
				}
			}
		}()
		return out, errp
	}
	mod.swarmPuller.Read = func(ctx *astral.Context, p *astral.Identity, ref *user.SwarmStateRef) (astral.Object, error) {
		obj, err := read(ctx, p, ref)
		if p.IsEqual(peer) && ref.ID.IsEqual(id) {
			return entry, nil
		}
		return obj, err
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
