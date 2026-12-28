package user

import (
	"errors"
	"fmt"
	"sync"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	vfsClient "github.com/astralp2p/astral-go/api/vfs/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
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

// peerFollow is one follow of the SwarmState files of a peer: vfs.watch on the
// folder of the set and on each kind folder, and vfs.ls of the kind folders.
//
// why the watch first: an entry added while the folders are listed is in the
// listing or in an event, or in both.
type peerFollow struct {
	peer  *astral.Identity
	files *vfsClient.Client
	ch    *channel.Channel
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
		files:   vfsClient.New(peer, client),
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

// list returns a ref for each entry file in the watched kind folders.
//
// why at once: a listing takes a round trip, and a peer may be far.
func (f *peerFollow) list(ctx *astral.Context) ([]*user.SwarmStateRef, error) {
	files := make([][]*vfs.Entry, len(f.kinds))
	errs := make([]error, len(f.kinds))
	watched := map[string]bool{}
	for _, kind := range f.watched {
		watched[kind] = true
	}

	var wg sync.WaitGroup
	for i, kind := range f.kinds {
		if !watched[kind] {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			files[i], errs[i] = f.files.Ls(ctx, f.peer, user.SwarmStateDir+"/"+kind)
		}()
	}
	wg.Wait()

	var refs []*user.SwarmStateRef
	for i, kind := range f.kinds {
		if errs[i] != nil {
			return nil, fmt.Errorf("list %v: %w", kind, errs[i])
		}
		for _, file := range files[i] {
			if ref := entryRef(kind, string(file.Name), &file.ID); ref != nil && !file.IsFolder() {
				refs = append(refs, ref)
			}
		}
	}
	return refs, nil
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
