package vfs

import (
	"slices"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// vfsWatches holds the watches of one VFS in memory. The lock of the VFS guards it.
//
// note: it is never dropped, because no operation deletes a VFS in this version.
// note: the removal of an entry removes its watches under the same lock, so a reused row ID never meets an old watch.
type vfsWatches struct {
	byEntry    map[int64][]*watch // keyed by row ID
	streams    uint64             // the open vfs.watch queries
	byCaller   map[string]uint64  // the open queries of each caller
	lastCookie astral.Uint32
}

// watch is one watch of a stream on one entry.
type watch struct {
	stream  *watchStream
	entryID int64
	wd      astral.Int32
	mask    astral.Uint32 // the event bits, and vfsapi.InOneshot
}

// entryEvent is an event for the watches of one entry. The WD is set when the event is published.
type entryEvent struct {
	entryID int64
	vfsapi.WatchEvent
}

func newVFSWatches() *vfsWatches {
	return &vfsWatches{byEntry: map[int64][]*watch{}, byCaller: map[string]uint64{}}
}

// nextCookie returns the cookie of the next move, never 0.
func (v *vfsWatches) nextCookie() astral.Uint32 {
	v.lastCookie++
	if v.lastCookie == 0 {
		v.lastCookie++
	}

	return v.lastCookie
}

// find returns the watch of a stream on an entry, or nil.
func (v *vfsWatches) find(s *watchStream, entryID int64) *watch {
	for _, w := range v.byEntry[entryID] {
		if w.stream == s {
			return w
		}
	}

	return nil
}

func (v *vfsWatches) add(w *watch) {
	v.byEntry[w.entryID] = append(v.byEntry[w.entryID], w)
	w.stream.watches[w.wd] = w
}

func (v *vfsWatches) remove(w *watch) {
	delete(w.stream.watches, w.wd)

	left := slices.DeleteFunc(v.byEntry[w.entryID], func(o *watch) bool { return o == w })
	if len(left) == 0 {
		delete(v.byEntry, w.entryID)
		return
	}
	v.byEntry[w.entryID] = left
}

// publish hands the events of one committed change to the streams whose watches they match, in order.
// The removal of an entry, and the first event of a one-shot watch, removes the watch.
//
// why: each stream gets its events as one batch, so an overflow never splits a change.
func (v *vfsWatches) publish(events []entryEvent) {
	batches := map[*watchStream][]*vfsapi.WatchEvent{}

	for _, e := range events {
		// why: remove changes the slice.
		for _, w := range slices.Clone(v.byEntry[e.entryID]) {
			match := w.mask&e.Mask&vfsapi.InAllEvents != 0
			if match {
				ev := e.WatchEvent
				ev.WD = w.wd
				batches[w.stream] = append(batches[w.stream], &ev)
			}

			if e.Mask&vfsapi.InDeleteSelf != 0 || match && w.mask&vfsapi.InOneshot != 0 {
				batches[w.stream] = append(batches[w.stream], &vfsapi.WatchEvent{WD: w.wd, Mask: vfsapi.InIgnored})
				v.remove(w)
			}
		}
	}

	for s, batch := range batches {
		s.queue.queueEvents(batch)
	}
}

// emit collects an event for the watches of an entry. An entry without a watch collects nothing.
func (c *change) emit(entryID int64, ev vfsapi.WatchEvent) {
	if c.watches == nil || len(c.watches.byEntry[entryID]) == 0 {
		return
	}

	c.events = append(c.events, entryEvent{entryID, ev})
}

// emitEntry collects the events of an entry that stays: each for its parent with its name, then for the entry.
func (c *change) emitEntry(row *dbEntry, masks ...astral.Uint32) {
	for _, mask := range masks {
		ev := newWatchEvent(row, mask)
		self := ev
		self.Name = ""

		c.emit(row.ParentID, ev)
		c.emit(row.ID, self)
	}
}

// emitMove collects the events of an entry that moved from a name in the folder oldParentID.
func (c *change) emitMove(row *dbEntry, oldParentID int64, oldName string) {
	if c.watches == nil {
		return
	}

	from, to := newWatchEvent(row, vfsapi.InMovedFrom), newWatchEvent(row, vfsapi.InMovedTo)
	from.Name = astral.String8(oldName)
	from.Cookie = c.watches.nextCookie()
	to.Cookie = from.Cookie

	// note: Linux sets no IN_ISDIR on IN_MOVE_SELF.
	self := newWatchEvent(row, vfsapi.InMoveSelf)
	self.Name, self.Mask = "", vfsapi.InMoveSelf

	c.emit(oldParentID, from)
	c.emit(row.ParentID, to)
	c.emit(row.ID, self)
}

// emitRemove collects the events of the removal of a row and every row below it, the deepest rows first. Call it
// before the rows are deleted.
//
// note: Linux sets no IN_ISDIR on IN_DELETE_SELF, and raises it before the IN_DELETE of the parent.
func (c *change) emitRemove(rowID int64) error {
	if c.watches == nil || len(c.watches.byEntry) == 0 {
		return nil
	}

	return c.tx.walkSubtree(rowID, func(row *dbEntry) {
		c.emit(row.ID, vfsapi.WatchEvent{Mask: vfsapi.InDeleteSelf})
		c.emit(row.ParentID, newWatchEvent(row, vfsapi.InDelete))
	})
}

// newWatchEvent returns an event about a row, with its name, and with its content when it is a file.
func newWatchEvent(row *dbEntry, mask astral.Uint32) vfsapi.WatchEvent {
	ev := vfsapi.WatchEvent{Mask: mask, Name: astral.String8(row.Name)}
	if row.isFolder() {
		ev.Mask |= vfsapi.InIsDir
	} else if row.ObjectID != nil {
		ev.ID = *row.ObjectID
	}

	return ev
}
