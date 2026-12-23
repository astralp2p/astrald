package vfs

import (
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
)

// addWatchFlags holds the flags an add_watch takes.
const addWatchFlags = vfsapi.InOnlyDir | vfsapi.InDontFollow | vfsapi.InExclUnlink | vfsapi.InMaskCreate |
	vfsapi.InMaskAdd | vfsapi.InOneshot

// watchInstance is one open vfs.watch query, the counterpart of an inotify file descriptor.
type watchInstance struct {
	vfs   *vfs
	hub   *watchHub
	queue *watchQueue

	// note: the lock of the VFS guards watches and lastWD.
	watches map[astral.Int32]*watch
	lastWD  astral.Int32

	answered chan struct{} // gets a value when an answer was sent
	stopped  chan struct{} // closed when sendQueued returned
}

// openWatch opens an instance on the VFS vfsID as caller. The caller closes it.
func (mod *Module) openWatch(ctx *astral.Context, caller, vfsID *astral.Identity) (*watchInstance, error) {
	v := mod.vfsOf(caller, vfsID)
	if _, err := v.volume(ctx, readAt("")); err != nil {
		return nil, err
	}

	unlock := mod.lockVFS(v.id)
	defer unlock()

	hub, _ := mod.watchHubs.Set(v.id.String(), newWatchHub())
	if hub.instances >= mod.config.WatchInstanceLimit {
		return nil, vfsapi.ErrTooManyInstances
	}
	hub.instances++

	return &watchInstance{
		vfs:      v,
		hub:      hub,
		queue:    newWatchQueue(mod.config.WatchQueueLimit),
		watches:  map[astral.Int32]*watch{},
		answered: make(chan struct{}, 1),
		stopped:  make(chan struct{}),
	}, nil
}

// close removes the watches of the instance.
func (in *watchInstance) close() {
	unlock := in.vfs.mod.lockVFS(in.vfs.id)
	defer unlock()

	for _, w := range in.watches {
		in.hub.remove(w)
	}
	in.hub.instances--
}

// add answers an add_watch request with the watch descriptor.
//
// why: the path is resolved before the lock, so the lock is held for one indexed read at any depth.
// why: a row ID is reused after a removal, so the creation time tells the resolved entry from a later one.
func (in *watchInstance) add(ctx *astral.Context, req *vfsapi.AddWatch) error {
	mod := in.vfs.mod

	vol, names, err := in.vfs.open(ctx, readAt(string(req.Path)))
	if err != nil {
		return err
	}
	if err = checkAddMask(req.Mask); err != nil {
		return err
	}

	row, err := mod.db.resolveEntry(vol, names)
	if err != nil {
		return err
	}
	if req.Mask&vfsapi.InOnlyDir != 0 && !row.isFolder() {
		return vfsapi.ErrNotAFolder
	}

	unlock := mod.lockVFS(in.vfs.id)
	defer unlock()

	current, err := mod.db.findEntry(row.ID)
	switch {
	case err != nil:
		return err
	case current.CreationTime != row.CreationTime:
		return vfsapi.ErrNotFound
	}

	wd, err := in.install(row.ID, req.Mask)
	if err != nil {
		return err
	}

	// why under the lock: the answer precedes every event of the watch.
	in.queue.pushAnswer(&vfsapi.WatchDescriptor{WD: wd})

	return nil
}

// install adds a watch on an entry, or changes the mask of the watch the instance has on it.
//
// note: the caller holds the lock of the VFS.
func (in *watchInstance) install(entryID int64, mask astral.Uint32) (astral.Int32, error) {
	kept := mask & (vfsapi.InAllEvents | vfsapi.InOneshot)

	if w := in.hub.find(in, entryID); w != nil {
		switch {
		case mask&vfsapi.InMaskCreate != 0:
			return 0, vfsapi.ErrAlreadyExists
		case mask&vfsapi.InMaskAdd != 0:
			w.mask |= kept
		default:
			w.mask = kept
		}
		return w.wd, nil
	}

	if uint64(len(in.watches)) >= in.vfs.mod.config.WatchLimit {
		return 0, vfsapi.ErrTooManyWatches
	}

	in.lastWD++
	in.hub.add(&watch{in: in, entryID: entryID, wd: in.lastWD, mask: kept})

	return in.lastWD, nil
}

// remove answers an rm_watch request: the last event of the watch, then ack.
func (in *watchInstance) remove(req *vfsapi.RmWatch) error {
	unlock := in.vfs.mod.lockVFS(in.vfs.id)
	defer unlock()

	w := in.watches[req.WD]
	if w == nil {
		return vfsapi.ErrInvalidWatch
	}
	in.hub.remove(w)

	in.queue.pushAnswer(&vfsapi.WatchEvent{WD: w.wd, Mask: vfsapi.InIgnored}, &astral.Ack{})

	return nil
}

// finish queues the error of a failed request as its answer and waits until the answer is sent.
//
// why: a caller that sends requests and reads no answer waits here, so its answers never pile up.
func (in *watchInstance) finish(err error) error {
	if err != nil {
		in.queue.pushAnswer(astral.Err(err))
	}

	select {
	case <-in.answered:
		return nil
	case <-in.stopped:
		return channel.ErrBreak
	}
}

// sendQueued sends the queued events and answers until ctx ends or a send fails. A failed send closes the channel.
func (in *watchInstance) sendQueued(ctx *astral.Context, ch *channel.Channel) {
	defer close(in.stopped)

	for {
		for obj := in.queue.pop(); obj != nil; obj = in.queue.pop() {
			if ch.Send(obj) != nil {
				ch.Close()
				return
			}
			if _, isEvent := obj.(*vfsapi.WatchEvent); !isEvent {
				in.answered <- struct{}{}
			}
		}

		select {
		case <-in.queue.ready:
		case <-ctx.Done():
			return
		}
	}
}

// checkAddMask refuses a mask without an event bit, with a bit add_watch does not take, or with two flags that
// exclude each other.
func checkAddMask(mask astral.Uint32) error {
	const exclusive = vfsapi.InMaskAdd | vfsapi.InMaskCreate

	switch {
	case mask&vfsapi.InAllEvents == 0,
		mask&^(vfsapi.InAllEvents|addWatchFlags) != 0,
		mask&exclusive == exclusive:
		return vfsapi.ErrInvalidMask
	}

	return nil
}
