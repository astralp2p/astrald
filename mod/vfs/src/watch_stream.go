package vfs

import (
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
)

// addWatchFlags holds the flags an add_watch takes.
const addWatchFlags = vfsapi.InOnlyDir | vfsapi.InDontFollow | vfsapi.InExclUnlink | vfsapi.InMaskCreate |
	vfsapi.InMaskAdd | vfsapi.InOneshot

// watchStream is one open vfs.watch query with its watches, the counterpart of an inotify file descriptor.
type watchStream struct {
	vfs        *vfs
	volID      int64
	vfsWatches *vfsWatches
	queue      *watchQueue

	// note: the lock of the VFS guards watches and lastWD.
	watches map[astral.Int32]*watch
	lastWD  astral.Int32
}

// openWatchStream opens a stream on the VFS for a caller that may read path, or the whole VFS when path is empty. The
// caller closes it.
//
// why a path: an external authorizer of the auth module may allow a caller some paths only.
// note: path limits no watch. Each add_watch asks for its own path.
func (v *vfs) openWatchStream(ctx *astral.Context, path string) (*watchStream, error) {
	vol, err := v.volume(ctx, readAt(path))
	if err != nil {
		return nil, err
	}
	if path != "" {
		if _, err = parsePath(path); err != nil {
			return nil, err
		}
	}

	unlock := v.mod.lockVFS(vol.ID)
	defer unlock()

	watches, _ := v.mod.vfsWatches.Set(vol.ID, newVFSWatches())
	// why a limit per caller: one caller must not take every place from the other readers of this VFS.
	// why not for the VFS identity: the places are its own.
	caller := v.caller.String()
	if watches.streams >= v.mod.config.WatchInstanceLimit ||
		!v.caller.IsEqual(v.id) && watches.byCaller[caller] >= v.mod.config.WatchCallerLimit {
		return nil, vfsapi.ErrTooManyInstances
	}
	watches.streams++
	watches.byCaller[caller]++

	return &watchStream{
		vfs:        v,
		volID:      vol.ID,
		vfsWatches: watches,
		queue:      newWatchQueue(v.mod.config.WatchQueueLimit),
		watches:    map[astral.Int32]*watch{},
	}, nil
}

// close removes the watches of the stream.
func (s *watchStream) close() {
	unlock := s.vfs.mod.lockVFS(s.volID)
	defer unlock()

	for _, w := range s.watches {
		s.vfsWatches.remove(w)
	}
	s.vfsWatches.streams--

	caller := s.vfs.caller.String()
	if s.vfsWatches.byCaller[caller]--; s.vfsWatches.byCaller[caller] == 0 {
		delete(s.vfsWatches.byCaller, caller)
	}
}

// handleAddWatch answers an add_watch request with the watch descriptor, or with the reason it is refused.
//
// why: the path is resolved before the lock, so the lock is held for one indexed read at any depth.
func (s *watchStream) handleAddWatch(ctx *astral.Context, req *vfsapi.AddWatch) error {
	row, err := s.resolveWatched(ctx, req)
	if err != nil {
		return s.queue.queueAnswer(astral.Err(err))
	}

	// why the answer is queued under the lock: it precedes every event of the watch.
	unlock := s.vfs.mod.lockVFS(s.volID)
	defer unlock()

	wd, err := s.setWatch(row, req.Mask)
	if err != nil {
		return s.queue.queueAnswer(astral.Err(err))
	}

	return s.queue.queueAnswer(&vfsapi.WatchDescriptor{WD: wd})
}

// handleRemoveWatch answers an rm_watch request with the last event of the watch and ack, or with an error.
func (s *watchStream) handleRemoveWatch(req *vfsapi.RmWatch) error {
	unlock := s.vfs.mod.lockVFS(s.volID)
	defer unlock()

	w := s.watches[req.WD]
	if w == nil {
		return s.queue.queueAnswer(astral.Err(vfsapi.ErrInvalidWatch))
	}
	s.vfsWatches.remove(w)

	return s.queue.queueAnswer(&vfsapi.WatchEvent{WD: w.wd, Mask: vfsapi.InIgnored}, &astral.Ack{})
}

// handleUnexpected answers an object that is no request with an error.
func (s *watchStream) handleUnexpected(obj astral.Object) error {
	return s.queue.queueAnswer(astral.Err(astral.NewErrUnexpectedObject(obj)))
}

// resolveWatched checks an add_watch request and returns the row its path names.
func (s *watchStream) resolveWatched(ctx *astral.Context, req *vfsapi.AddWatch) (*dbEntry, error) {
	vol, names, err := s.vfs.open(ctx, readAt(string(req.Path)))
	if err != nil {
		return nil, err
	}
	if err = checkAddMask(req.Mask); err != nil {
		return nil, err
	}

	row, err := s.vfs.mod.db.resolveEntry(vol, names)
	if err != nil {
		return nil, err
	}
	if req.Mask&vfsapi.InOnlyDir != 0 && !row.isFolder() {
		return nil, vfsapi.ErrNotAFolder
	}

	return row, nil
}

// setWatch adds a watch on the entry of a row, or changes the mask of the watch the stream has on it.
//
// note: the caller holds the lock of the VFS.
// why: a row ID is reused after a removal, so the creation time tells the resolved entry from a later one.
func (s *watchStream) setWatch(row *dbEntry, mask astral.Uint32) (astral.Int32, error) {
	current, err := s.vfs.mod.db.findEntry(row.ID)
	switch {
	case err != nil:
		return 0, err
	case current.CreationTime != row.CreationTime:
		return 0, vfsapi.ErrNotFound
	}

	kept := mask & (vfsapi.InAllEvents | vfsapi.InOneshot)

	if w := s.vfsWatches.find(s, row.ID); w != nil {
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

	if uint64(len(s.watches)) >= s.vfs.mod.config.WatchLimit {
		return 0, vfsapi.ErrTooManyWatches
	}

	s.lastWD++
	s.vfsWatches.add(&watch{stream: s, entryID: row.ID, wd: s.lastWD, mask: kept})

	return s.lastWD, nil
}

// sendLoop sends the queued events and answers until ctx ends or a send fails. A failed send closes the channel, and
// so does one that stalls for the send timeout.
//
// why: a caller that stays connected and stops reading would hold its place under the instance limit.
func (s *watchStream) sendLoop(ctx *astral.Context, ch *channel.Channel) {
	for {
		for obj := s.queue.pop(); obj != nil; obj = s.queue.pop() {
			if ch.SendTimeout(obj, s.vfs.mod.config.WatchSendTimeout) != nil {
				ch.Close()
				return
			}
		}

		select {
		case <-s.queue.ready:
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
