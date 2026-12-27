package vfs

import (
	"errors"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
)

// change is one change to a VFS: the transaction it runs in and the VFS it changes.
//
// note: vol was read before the lock, so a change uses vol.ID, vol.Identity and vol.RootID only.
// note: checkLimits reads the limits of the identity inside the transaction.
type change struct {
	tx       *DB
	vol      *dbVolume
	defaults identityLimits // the config's limits, for each limit vfs.set_quota never set for the identity
	now      int64          // the module's clock when the change began, for the notes of replaced directories
	cleared  bool           // the change cleared folder IDs
	plans    []*dirPlan     // the directories the answer of the change names, stored after the commit

	watches *vfsWatches  // the watches of the VFS, or nil when no vfs.watch was opened on it
	events  []entryEvent // published after the commit
}

// changeVFS runs one change to a VFS: one transaction under the lock of the VFS. A change that cleared folder IDs
// makes the VFS pending. After the commit, the directories the answer names are stored.
//
// note: a change that fails rolls back, notes nothing, stores nothing and raises no event.
func (mod *Module) changeVFS(vol *dbVolume, fn func(c *change) error) error {
	c := &change{vol: vol, defaults: mod.config.identityLimits(), now: mod.clock.Now().UnixNano()}

	err := mod.runLockedTxThen(vol.ID, func(tx *DB) error {
		c.tx = tx
		c.watches, _ = mod.vfsWatches.Get(vol.ID)
		return fn(c)
	}, func() {
		if c.cleared {
			mod.sched.noteChange(vol.ID, mod.clock.Now())
		}
		if len(c.events) > 0 {
			c.watches.publish(c.events)
		}
	})
	if err != nil || len(c.plans) == 0 {
		return err
	}

	unlock := mod.lockCompute(vol.ID)
	defer unlock()

	for _, plan := range c.plans {
		mod.storePlanLogged(plan)
	}

	return nil
}

// clearFolderIDs clears the cached IDs from a folder up and notes the change. Every change clears through it.
func (c *change) clearFolderIDs(folderID int64) error {
	c.cleared = true

	return c.tx.clearFolderIDs(folderID, c.now)
}

// checkLimits refuses a change that grew the usage of the identity of the VFS above one of the identity's limits:
// the bytes with vfsapi.ErrQuotaExceeded, the inodes with vfsapi.ErrNoInodesLeft. No VFS has limits of its own.
//
// why: a limit below the usage is accepted (vfs.set_quota); it refuses growth and leaves the rest alone.
// why: the limits are read inside the change, so a vfs.set_quota acked before the change holds for it.
// note: a change touches one VFS, so the identity grows exactly when the VFS grows.
func (c *change) checkLimits(before vfsUsage) error {
	after, err := c.tx.measureUsage(c.vol.ID)
	if err != nil {
		return err
	}

	limits, err := c.tx.findIdentityLimits(c.vol.Identity, c.defaults)
	if err != nil {
		return err
	}

	total, err := c.tx.measureIdentityUsage(c.vol.Identity)
	if err != nil {
		return err
	}

	// why: the identity grew by what the VFS grew, so before is the total less that growth.
	return checkGrowth(subUsage(total, after, before), total, vfsUsage{Bytes: limits.Bytes, Inodes: limits.Inodes})
}

// checkGrowth refuses a growth from before to after above a limit; a limit of 0 means no limit.
func checkGrowth(before, after, limits vfsUsage) error {
	if limits.Bytes > 0 && after.Bytes > limits.Bytes && after.Bytes > before.Bytes {
		return vfsapi.ErrQuotaExceeded
	}

	if limits.Inodes > 0 && after.Inodes > limits.Inodes && after.Inodes > before.Inodes {
		return vfsapi.ErrNoInodesLeft
	}

	return nil
}

// subUsage returns total less the growth from before to after, field by field.
func subUsage(total, after, before vfsUsage) vfsUsage {
	return vfsUsage{
		Bytes:  total.Bytes - after.Bytes + before.Bytes,
		Inodes: total.Inodes - after.Inodes + before.Inodes,
	}
}

// addEntry inserts a new entry into a folder. The entry and the folder get the same node time, and the folder IDs
// from the folder up are cleared. The node time is also the creation time of the entry.
//
// note: addEntry sets VolumeID, ParentID, ModTime and CreationTime on row.
func (c *change) addEntry(parent, row *dbEntry) error {
	now := nodeTime()

	row.VolumeID = parent.VolumeID
	row.ParentID = parent.ID
	row.ModTime = now
	row.CreationTime = now

	if row.ObjectID != nil && !row.isFolder() {
		if err := c.gainContent(row.ObjectID); err != nil {
			return err
		}
	}

	if err := c.tx.insertEntry(row); err != nil {
		return err
	}

	if err := c.tx.addUsage(c.vol.ID, 0, 1); err != nil {
		return err
	}

	c.emitEntry(row, vfsapi.InCreate)

	return c.markFolderChanged(parent.ID, now)
}

// markFolderChanged sets the time of a folder and clears the folder IDs from the folder up.
func (c *change) markFolderChanged(folderID, now int64) error {
	if err := c.tx.setEntryTime(folderID, now); err != nil {
		return err
	}

	return c.clearFolderIDs(folderID)
}

// makeFolders walks the names from the root of the VFS, creates every missing folder and returns the last
// folder. A file on the way answers vfsapi.ErrNotAFolder.
func (c *change) makeFolders(names []string) (*dbEntry, error) {
	row, err := c.tx.findEntry(c.vol.RootID)
	if err != nil {
		return nil, err
	}

	for _, name := range names {
		child, err := c.tx.findChild(row.ID, name)
		switch {
		case errors.Is(err, vfsapi.ErrNotFound):
			child = &dbEntry{Name: name, Flags: uint16(vfsapi.FlagFolder)}
			if err = c.addEntry(row, child); err != nil {
				return nil, err
			}
		case err != nil:
			return nil, err
		}

		if !child.isFolder() {
			return nil, vfsapi.ErrNotAFolder
		}

		row = child
	}

	return row, nil
}

// fillEntry returns a row as an entry. A folder whose ObjectID is cleared gets it planned; changeVFS stores the
// plan after the commit.
func (c *change) fillEntry(row *dbEntry) (*vfsapi.Entry, error) {
	if !row.isFolder() || row.ObjectID != nil {
		return row.toEntry(), nil
	}

	plan, err := planFolder(c.tx, c.vol.ID, row, 0)
	if err != nil {
		return nil, err
	}

	c.plans = append(c.plans, plan)
	row.ObjectID = &plan.ID

	return row.toEntry(), nil
}
