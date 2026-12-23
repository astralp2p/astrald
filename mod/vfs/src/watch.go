package vfs

import (
	"slices"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// watchHub holds the watches of one VFS in memory. The lock of the VFS guards it.
//
// note: a hub is never dropped, because no operation deletes a VFS in this version.
// note: the removal of an entry removes its watches under the same lock, so a reused row ID never meets an old watch.
type watchHub struct {
	byEntry    map[int64][]*watch // keyed by row ID
	instances  uint64
	lastCookie astral.Uint32
}

// watch is one watch of an instance on one entry.
type watch struct {
	in      *watchInstance
	entryID int64
	wd      astral.Int32
	mask    astral.Uint32 // the event bits, and vfsapi.InOneshot
}

// entryEvent is an event for the watches of one entry. The WD is set when the event is published.
type entryEvent struct {
	entryID int64
	vfsapi.WatchEvent
}

func newWatchHub() *watchHub { return &watchHub{byEntry: map[int64][]*watch{}} }

// nextCookie returns the cookie of the next move, never 0.
func (h *watchHub) nextCookie() astral.Uint32 {
	h.lastCookie++
	if h.lastCookie == 0 {
		h.lastCookie++
	}

	return h.lastCookie
}

// find returns the watch of an instance on an entry, or nil.
func (h *watchHub) find(in *watchInstance, entryID int64) *watch {
	for _, w := range h.byEntry[entryID] {
		if w.in == in {
			return w
		}
	}

	return nil
}

func (h *watchHub) add(w *watch) {
	h.byEntry[w.entryID] = append(h.byEntry[w.entryID], w)
	w.in.watches[w.wd] = w
}

func (h *watchHub) remove(w *watch) {
	delete(w.in.watches, w.wd)

	left := slices.DeleteFunc(h.byEntry[w.entryID], func(o *watch) bool { return o == w })
	if len(left) == 0 {
		delete(h.byEntry, w.entryID)
		return
	}
	h.byEntry[w.entryID] = left
}

// publish hands the events of one committed change to the instances whose watches they match, in order.
// The removal of an entry, and the first event of a one-shot watch, removes the watch.
//
// why: each instance gets its events as one batch, so an overflow never splits a change.
func (h *watchHub) publish(events []entryEvent) {
	batches := map[*watchInstance][]*vfsapi.WatchEvent{}

	for _, e := range events {
		// why: remove changes the slice.
		for _, w := range slices.Clone(h.byEntry[e.entryID]) {
			match := w.mask&e.Mask&vfsapi.InAllEvents != 0
			if match {
				ev := e.WatchEvent
				ev.WD = w.wd
				batches[w.in] = append(batches[w.in], &ev)
			}

			if e.Mask&vfsapi.InDeleteSelf != 0 || match && w.mask&vfsapi.InOneshot != 0 {
				batches[w.in] = append(batches[w.in], &vfsapi.WatchEvent{WD: w.wd, Mask: vfsapi.InIgnored})
				h.remove(w)
			}
		}
	}

	for in, batch := range batches {
		in.queue.pushEvents(batch)
	}
}

// emit collects an event for the watches of an entry. An entry without a watch collects nothing.
func (c *change) emit(entryID int64, ev vfsapi.WatchEvent) {
	if c.hub == nil || len(c.hub.byEntry[entryID]) == 0 {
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
	if c.hub == nil {
		return
	}

	from, to := newWatchEvent(row, vfsapi.InMovedFrom), newWatchEvent(row, vfsapi.InMovedTo)
	from.Name = astral.String8(oldName)
	from.Cookie = c.hub.nextCookie()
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
	if c.hub == nil || len(c.hub.byEntry) == 0 {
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
