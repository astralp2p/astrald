package vfs

import (
	"errors"
	"math"

	"github.com/astralp2p/astral-go/api/objects"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
)

// computeAllowance checks the target of a write and returns how many bytes the stream may carry: the bytes left
// under the byte limit of the identity of the VFS, over all its VFSes, plus the size of the file being replaced.
//
// note: a coarse bound; the exact check runs in the transaction after the commit.
func (mod *Module) computeAllowance(vol *dbVolume, names []string) (uint64, error) {
	replaced, err := mod.findReplacedFile(vol, names)
	if err != nil {
		return 0, err
	}

	limits, err := mod.db.findIdentityLimits(vol.Identity, mod.config.identityLimits())
	if err != nil {
		return 0, err
	}

	total, err := mod.db.measureIdentityUsage(vol.Identity)
	if err != nil {
		return 0, err
	}

	allowed := bytesLeft(total.Bytes, limits.Bytes)
	if replaced != nil && replaced.ObjectID != nil && allowed != math.MaxUint64 {
		allowed += min(replaced.ObjectID.Size, math.MaxUint64-allowed)
	}

	return allowed, nil
}

// bytesLeft returns the bytes left under a limit; a limit of 0 leaves math.MaxUint64.
func bytesLeft(used, limit uint64) uint64 {
	if limit == 0 {
		return math.MaxUint64
	}

	return limit - min(used, limit)
}

// findReplacedFile returns the file a write would replace, or nil when the path names no entry yet. A folder at the
// path answers vfsapi.ErrIsAFolder, a file on the way vfsapi.ErrNotAFolder.
func (mod *Module) findReplacedFile(vol *dbVolume, names []string) (*dbEntry, error) {
	row, err := mod.db.resolveEntry(vol, names)
	switch {
	case errors.Is(err, vfsapi.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	case row.isFolder():
		return nil, vfsapi.ErrIsAFolder
	}

	return row, nil
}

// openWriter opens a writer in the default write repository, the group local.
func (mod *Module) openWriter(ctx *astral.Context) (objects.Writer, error) {
	repo := mod.Objects.WriteDefault()
	if repo == nil {
		return nil, vfsapi.ErrNoStorage
	}

	w, err := repo.Create(ctx, nil)
	if err != nil {
		mod.log.Logv(1, "open writer in %v: %v", repo.Label(), err)
		return nil, vfsapi.ErrNoStorage
	}

	return w, nil
}

// receiveContent copies blobs into w until the commit message, then commits and answers the entry. It answers a nil
// entry when the stream ends before the commit message.
func receiveContent(ctx *astral.Context, ch *channel.Channel, w vfsapi.FileWriter) (entry *vfsapi.Entry, err error) {
	err = ch.Switch(
		func(blob *astral.Blob) error {
			_, err := w.Write(*blob)
			return err
		},
		func(*objects.CommitMsg) (err error) {
			if entry, err = w.Commit(); err != nil {
				return err
			}
			return channel.ErrBreak
		},
		channel.WithContext(ctx),
	)
	return entry, err
}

// recordFile records the committed content at the path in one change: missing parents are created, a file there
// is replaced, and the byte and inode limits of the identity are checked exactly.
func (mod *Module) recordFile(vol *dbVolume, names []string, id astral.ObjectID) (row *dbEntry, err error) {
	err = mod.changeVFS(vol, func(c *change) error {
		before, err := c.tx.measureUsage(c.vol.ID)
		if err != nil {
			return err
		}

		parent, err := c.makeFolders(names[:len(names)-1])
		if err != nil {
			return err
		}

		if row, err = c.putFile(parent, names[len(names)-1], id); err != nil {
			return err
		}

		return c.checkLimits(before)
	})

	return row, err
}

// putFile inserts a file into a folder or replaces the content of the file there.
//
// note: replacing content sets the file's time and leaves the folder's time alone (VFS 6, section 7).
func (c *change) putFile(parent *dbEntry, name string, id astral.ObjectID) (*dbEntry, error) {
	row, err := c.tx.findChild(parent.ID, name)
	switch {
	case errors.Is(err, vfsapi.ErrNotFound):
		row = &dbEntry{Name: name, ObjectID: &id}
		if err = c.addEntry(parent, row); err != nil {
			return nil, err
		}
		if id.Size > 0 {
			c.emitEntry(row, vfsapi.InModify)
		}
		c.emitEntry(row, vfsapi.InCloseWrite)
		return row, nil
	case err != nil:
		return nil, err
	case row.isFolder():
		return nil, vfsapi.ErrIsAFolder
	}

	replaced := row.ObjectID
	if err = c.gainContent(&id); err != nil {
		return nil, err
	}

	row.ObjectID, row.ModTime = &id, nodeTime()

	if err = c.tx.setFileContent(row.ID, row.ObjectID, row.ModTime); err != nil {
		return nil, err
	}

	if replaced != nil {
		if err = c.dropContent(replaced); err != nil {
			return nil, err
		}
	}

	c.emitEntry(row, vfsapi.InModify, vfsapi.InCloseWrite)

	return row, c.clearFolderIDs(parent.ID)
}
