package user

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/core"
)

const (
	// followKindMask is the mask of the watch on each kind folder of a peer.
	followKindMask = vfs.InCloseWrite | vfs.InMovedTo | swarmFolderGone | vfs.InOnlyDir
	// followRootMask is the mask of the watch on the root of the VFS.
	followRootMask = vfs.InCreate | vfs.InMovedTo | swarmFolderGone | vfs.InOnlyDir
)

// maxFollowFiles is how many files the listings of one follow may name.
// why: the listings are held in memory, and any linked node may be the peer.
const maxFollowFiles = 1 << 17

// errTooManyFiles ends a follow of a peer that lists more than maxFollowFiles.
var errTooManyFiles = errors.New("too many files listed")

// swarmFollower follows the SwarmState files of a peer as this node: vfs.watch
// on the root of the peer's VFS user.SwarmStateVFS and on each kind folder, and
// vfs.ls of the kind folders. It serves one Follow.
//
// why the watch first: an entry added while the folders are listed is in the
// listing or in an event, or in both.
type swarmFollower struct {
	mod    *Module
	peer   *astral.Identity
	client *astrald.Client
	// kinds names the kind folders to follow (swarmstate.Kinds.Names).
	kinds []string
	// ch is the vfs.watch stream.
	ch *channel.Channel
	// folders maps a watch to its kind folder, and to "" for the root.
	folders map[astral.Int32]string
}

func (mod *Module) newSwarmFollower(peer *astral.Identity) *swarmFollower {
	return &swarmFollower{
		mod:     mod,
		peer:    peer,
		client:  core.NewClientAs(mod.node, mod.node.Identity()).WithTarget(peer),
		kinds:   mod.kinds.swarm.Names(),
		folders: map[astral.Int32]string{},
	}
}

// Follow streams a ref for each entry file of the peer, a nil ref, then a ref
// for each file written later. The error is valid once the channel closes.
func (f *swarmFollower) Follow(ctx *astral.Context) (<-chan *user.SwarmStateRef, *error) {
	out, errPtr := make(chan *user.SwarmStateRef), new(error)
	go func() {
		defer close(out)
		*errPtr = f.run(ctx, out)
		if ctx.Err() != nil {
			*errPtr = ctx.Err()
		}
	}()
	return out, errPtr
}

// run sends the refs of the follow to out until the follow ends, and returns
// the reason.
//
// note: the context identity must be the node too, or the link relays for the
// caller (core/router_adapter.go).
func (f *swarmFollower) run(ctx *astral.Context, out chan<- *user.SwarmStateRef) (err error) {
	ctx = ctx.WithIdentity(f.mod.node.Identity())

	// why the path: the peer allows a member each path of the set by name, and
	// an opening without a path asks for the whole VFS.
	f.ch, err = f.client.QueryChannel(ctx, vfs.MethodWatch, f.args("/"))
	if err != nil {
		return err
	}
	defer f.ch.Close()

	if err := f.watch(ctx); err != nil {
		return err
	}
	refs, err := f.list(ctx)
	if err != nil {
		return err
	}

	for _, ref := range append(refs, nil) {
		if err := sig.Send(ctx, out, ref); err != nil {
			return err
		}
	}
	return f.forward(ctx, out)
}

// args returns the arguments that name path in the VFS of the peer's set.
func (f *swarmFollower) args(path string) query.Args {
	return query.Args{"vfs": f.peer.String(), "name": user.SwarmStateVFS, "path": path}
}

// watch adds a watch on the root and on each kind folder. A kind folder the peer
// lacks gets none; an event of the root reports it later.
func (f *swarmFollower) watch(ctx *astral.Context) error {
	err := f.ch.Switch(channel.ExpectAck, channel.PassErrors, channel.FailOnEOF(), channel.WithContext(ctx))
	if err != nil {
		return err
	}

	// note: the peer answers in order, so the root comes first.
	asked := append([]string{""}, f.kinds...)
	for _, kind := range asked {
		req := &vfs.AddWatch{Path: astral.String16("/" + kind), Mask: followKindMask}
		if kind == "" {
			req.Mask = followRootMask
		}
		if err := f.ch.Send(req); err != nil {
			return err
		}
	}

	answered := func() error {
		if asked = asked[1:]; len(asked) == 0 {
			return channel.ErrBreak
		}
		return nil
	}
	return f.ch.Switch(
		func(d *vfs.WatchDescriptor) error {
			f.folders[d.WD] = asked[0]
			return answered()
		},
		func(e *astral.ErrorMessage) error {
			if asked[0] == "" || !errors.Is(e, vfs.ErrNotFound) {
				return e
			}
			return answered()
		},
		// note: the listing that follows holds the file of an event that comes here.
		func(e *vfs.WatchEvent) error {
			_, err := f.eventRef(e)
			return err
		},
		channel.FailOnEOF(),
		channel.WithContext(ctx),
	)
}

// entryFile is the ref of an entry file and the time the file was written.
type entryFile struct {
	ref     *user.SwarmStateRef
	written astral.Time
}

// compareWritten orders entry files by the time they were written.
func compareWritten(a, b entryFile) int {
	return a.written.Time().Compare(b.written.Time())
}

// list returns a ref for each entry file in the watched kind folders, the oldest
// file first.
//
// why at once: a listing takes a round trip, and a peer may be far.
// why the oldest first: the peer wrote the anchor of an entry before the entry,
// so most entries are admitted as they are read. The times are the peer's, so
// the Puller does not rely on the order.
func (f *swarmFollower) list(ctx *astral.Context) ([]*user.SwarmStateRef, error) {
	ctx, cancel := ctx.WithCancel()
	defer cancel()

	var wg sync.WaitGroup
	var mu sync.Mutex
	var count atomic.Int64
	var listed []entryFile
	var failed error
	for _, kind := range f.folders {
		if kind == "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			entries, err := f.listFolder(ctx, kind, &count)
			mu.Lock()
			defer mu.Unlock()
			if err != nil && failed == nil {
				failed = fmt.Errorf("list %v: %w", kind, err)
				cancel()
			}
			listed = append(listed, entries...)
		}()
	}
	wg.Wait()
	if failed != nil {
		return nil, failed
	}

	slices.SortStableFunc(listed, compareWritten)
	refs := make([]*user.SwarmStateRef, len(listed))
	for i, e := range listed {
		refs[i] = e.ref
	}
	return refs, nil
}

// listFolder lists the entry files in the folder of kind. It adds each entry
// the peer sends to count, and ends once count is above maxFollowFiles.
func (f *swarmFollower) listFolder(ctx *astral.Context, kind string, count *atomic.Int64) (listed []entryFile, err error) {
	ch, err := f.client.QueryChannel(ctx, vfs.MethodLs, f.args("/"+kind))
	if err != nil {
		return nil, err
	}
	defer ch.Close()

	err = ch.Switch(
		func(file *vfs.Entry) error {
			if count.Add(1) > maxFollowFiles {
				return errTooManyFiles
			}
			if ref := entryRef(kind, string(file.Name), &file.ID); ref != nil && !file.IsFolder() {
				listed = append(listed, entryFile{ref: ref, written: file.ModTime})
			}
			return nil
		},
		channel.BreakOnEOS,
		channel.PassErrors,
		channel.FailOnEOF(),
		channel.WithContext(ctx),
	)
	return listed, err
}

// forward sends a ref for each file the peer writes, until the follow ends.
func (f *swarmFollower) forward(ctx *astral.Context, out chan<- *user.SwarmStateRef) error {
	return f.ch.Switch(
		func(e *vfs.WatchEvent) error {
			ref, err := f.eventRef(e)
			if ref == nil {
				return err
			}
			return sig.Send(ctx, out, ref)
		},
		channel.PassErrors,
		channel.FailOnEOF(),
		channel.WithContext(ctx),
	)
}

// eventRef returns the ref of the entry file an event names, or nil when it
// names none. It returns errSwarmWatchLost when the watches may miss an entry:
// events were dropped, a watched folder is gone, or the peer has a new kind
// folder.
func (f *swarmFollower) eventRef(e *vfs.WatchEvent) (*user.SwarmStateRef, error) {
	if e.Mask&(swarmFolderGone|vfs.InIgnored|vfs.InQOverflow) != 0 {
		return nil, errSwarmWatchLost
	}
	kind := f.folders[e.WD]
	if kind != "" {
		return entryRef(kind, string(e.Name), &e.ID), nil
	}
	for _, known := range f.kinds {
		if string(e.Name) == known {
			return nil, errSwarmWatchLost
		}
	}
	return nil, nil
}

// entryRef returns the ref of the file name with the content id in the folder
// of kind, or nil when the name is not the ID of the content.
//
// why the check: the peer refuses a read of such a file, and a failed read ends
// the follow (swarmsync.ErrNotRead).
func entryRef(kind, name string, id *astral.ObjectID) *user.SwarmStateRef {
	named, err := astral.ParseID(name)
	if err != nil || !named.IsEqual(id) {
		return nil
	}
	return &user.SwarmStateRef{ID: named, Kind: astral.String8(kind)}
}
