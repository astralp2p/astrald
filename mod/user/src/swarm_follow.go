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
	// followRootMask is the mask of the watch on the folder of the set.
	followRootMask = vfs.InCreate | vfs.InMovedTo | swarmFolderGone | vfs.InOnlyDir
)

// maxFollowFiles is how many files the listings of one follow may name.
// why: the listings are held in memory, and any linked node may be the peer.
const maxFollowFiles = 1 << 17

// errTooManyFiles ends a follow of a peer that lists more than maxFollowFiles.
var errTooManyFiles = errors.New("too many files listed")

// peerFollow is one follow of the SwarmState files of a peer: vfs.watch on the
// folder of the set and on each kind folder, and vfs.ls of the kind folders.
//
// why the watch first: an entry added while the folders are listed is in the
// listing or in an event, or in both.
type peerFollow struct {
	peer   *astral.Identity
	client *astrald.Client
	ch     *channel.Channel
	// kinds names the kind folders to follow (swarmstate.Kinds.Names).
	kinds []string
	// watched maps a watch to its kind folder, and to "" for the root.
	watched map[astral.Int32]string
}

// followSwarmStateOf follows the SwarmState files of peer as this node: a ref
// for each entry file, a nil ref, then a ref for each file written later. The
// error is valid once the channel closes.
func (mod *Module) followSwarmStateOf(ctx *astral.Context, peer *astral.Identity) (<-chan *user.SwarmStateRef, *error) {
	out, errPtr := make(chan *user.SwarmStateRef), new(error)
	go func() {
		defer close(out)
		*errPtr = mod.streamSwarmStateOf(ctx, peer, mod.kinds.swarm.Names(), out)
		if ctx.Err() != nil {
			*errPtr = ctx.Err()
		}
	}()
	return out, errPtr
}

// streamSwarmStateOf sends the refs of a follow of the kind folders of peer to
// out until the follow ends, and returns the reason.
//
// note: the context identity must be the node too, or the link relays for the
// caller (core/router_adapter.go).
func (mod *Module) streamSwarmStateOf(ctx *astral.Context, peer *astral.Identity, kinds []string, out chan<- *user.SwarmStateRef) error {
	self := mod.node.Identity()
	ctx = ctx.WithIdentity(self)
	client := core.NewClientAs(mod.node, self)

	// why the path: a member may read /swarmstate and not the whole VFS.
	args := query.Args{"vfs": peer.String(), "path": user.SwarmStateDir}
	ch, err := client.WithTarget(peer).QueryChannel(ctx, vfs.MethodWatch, args)
	if err != nil {
		return err
	}
	defer ch.Close()

	f := &peerFollow{
		peer:    peer,
		client:  client.WithTarget(peer),
		ch:      ch,
		kinds:   kinds,
		watched: map[astral.Int32]string{},
	}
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
	return f.live(ctx, out)
}

// watch adds a watch on the folder of the set and on each kind folder. A kind
// folder the peer lacks gets none; an event of the root reports it later.
func (f *peerFollow) watch(ctx *astral.Context) error {
	err := f.ch.Switch(channel.ExpectAck, channel.PassErrors, channel.FailOnEOF(), channel.WithContext(ctx))
	if err != nil {
		return err
	}

	// note: the peer answers in order, so the root comes first.
	asked := append([]string{""}, f.kinds...)
	for _, kind := range asked {
		req := &vfs.AddWatch{Path: user.SwarmStateDir, Mask: followRootMask}
		if kind != "" {
			req = &vfs.AddWatch{Path: astral.String16(user.SwarmStateDir + "/" + kind), Mask: followKindMask}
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
			f.watched[d.WD] = asked[0]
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
			_, err := f.refOf(e)
			return err
		},
		channel.FailOnEOF(),
		channel.WithContext(ctx),
	)
}

// listedEntry is the ref of an entry file and the time the peer wrote the file.
type listedEntry struct {
	ref     *user.SwarmStateRef
	written astral.Time
}

// list returns a ref for each entry file in the watched kind folders, the oldest
// file first.
//
// why at once: a listing takes a round trip, and a peer may be far.
// why the oldest first: the peer wrote the anchor of an entry before the entry,
// so most entries are admitted as they are read. The times are the peer's, so
// the Puller does not rely on the order.
func (f *peerFollow) list(ctx *astral.Context) ([]*user.SwarmStateRef, error) {
	ctx, cancel := ctx.WithCancel()
	defer cancel()

	var wg sync.WaitGroup
	var mu sync.Mutex
	var count atomic.Int64
	var listed []listedEntry
	var failed error
	for _, kind := range f.watched {
		if kind == "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			entries, err := f.listKind(ctx, kind, &count)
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

	slices.SortStableFunc(listed, func(a, b listedEntry) int { return a.written.Time().Compare(b.written.Time()) })
	refs := make([]*user.SwarmStateRef, len(listed))
	for i, e := range listed {
		refs[i] = e.ref
	}
	return refs, nil
}

// listKind lists the entry files in the folder of kind. It adds each entry the
// peer sends to count, and ends once count is above maxFollowFiles.
func (f *peerFollow) listKind(ctx *astral.Context, kind string, count *atomic.Int64) (listed []listedEntry, err error) {
	args := query.Args{"vfs": f.peer.String(), "path": user.SwarmStateDir + "/" + kind}
	ch, err := f.client.QueryChannel(ctx, vfs.MethodLs, args)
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
				listed = append(listed, listedEntry{ref: ref, written: file.ModTime})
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

// live sends a ref for each file the peer writes, until the follow ends.
func (f *peerFollow) live(ctx *astral.Context, out chan<- *user.SwarmStateRef) error {
	return f.ch.Switch(
		func(e *vfs.WatchEvent) error {
			ref, err := f.refOf(e)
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

// refOf returns the ref of the entry file an event names, or nil when it names
// none. It returns errSwarmWatchLost when the watches may miss an entry: events
// were dropped, a watched folder is gone, or the peer has a new kind folder.
func (f *peerFollow) refOf(e *vfs.WatchEvent) (*user.SwarmStateRef, error) {
	if e.Mask&(swarmFolderGone|vfs.InIgnored|vfs.InQOverflow) != 0 {
		return nil, errSwarmWatchLost
	}
	kind := f.watched[e.WD]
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
