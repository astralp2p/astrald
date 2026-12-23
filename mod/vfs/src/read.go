package vfs

import (
	"io"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/routing"
)

// readRepository is the repository group that holds VFS content.
const readRepository = "local"

// readEntry returns the entry of a row as it is answered. The ID of a folder is its directory ObjectID, computed
// from the folders below it when it is cleared.
//
// note: a caller must not hold the lock of the VFS, nor be inside a transaction; the computation takes both.
func (mod *Module) readEntry(vol *dbVolume, row *dbEntry) (*vfsapi.Entry, error) {
	if row.isFolder() {
		id, err := mod.folderObjectID(vol.ID, row.ID)
		if err != nil {
			return nil, err
		}
		row.ObjectID = &id
	}

	return row.toEntry(), nil
}

// listFolder returns the children of the folder at a path, in one read transaction.
func (mod *Module) listFolder(vol *dbVolume, names []string) (rows []*dbEntry, err error) {
	err = mod.db.inTx(func(tx *DB) error {
		folder, err := tx.resolveEntry(vol, names)
		if err != nil {
			return err
		}
		if !folder.isFolder() {
			return vfsapi.ErrNotAFolder
		}

		rows, err = tx.listChildren(folder.ID)

		return err
	})

	return rows, err
}

// findFileID returns the ObjectID of the content of the file at a path. A path that names a folder fails.
func (mod *Module) findFileID(vol *dbVolume, names []string) (id astral.ObjectID, err error) {
	row, err := mod.db.resolveEntry(vol, names)
	if err != nil {
		return id, err
	}
	if row.isFolder() {
		return id, vfsapi.ErrIsAFolder
	}
	if row.ObjectID == nil {
		return id, vfsapi.ErrNotFound
	}

	return *row.ObjectID, nil
}

// fillVolumeState fills the evaluator, the usage and the limits of info from one transaction. The evaluator is the
// identity's. Usage and Inodes are the totals of the identity over all its VFSes, and Quota, InodeLimit and VFSLimit
// its limits in effect, a limit vfs.set_quota never set taken from the config. VFSUsage and VFSInodes are the usage
// of this VFS alone, and VFSCount is the number of VFSes of the identity.
func (mod *Module) fillVolumeState(tx *DB, volID int64, info *vfsapi.Info) error {
	vol, err := tx.findVolumeByID(volID)
	if err != nil {
		return err
	}

	identity, err := tx.findIdentity(vol.Identity)
	if err != nil {
		return err
	}
	limits := identity.limits(mod.config.identityLimits())

	total, err := tx.measureIdentityUsage(vol.Identity)
	if err != nil {
		return err
	}

	count, err := tx.countVolumes(vol.Identity)
	if err != nil {
		return err
	}

	info.Evaluator = astral.String8(identity.Evaluator)
	info.Usage, info.Inodes = astral.Uint64(total.Bytes), astral.Uint64(total.Inodes)
	info.Quota, info.InodeLimit = astral.Uint64(limits.Bytes), astral.Uint64(limits.Inodes)
	info.VFSUsage, info.VFSInodes = astral.Uint64(vol.Bytes), astral.Uint64(vol.Inodes)
	info.VFSCount, info.VFSLimit = astral.Uint64(count), astral.Uint64(limits.VFSes)

	return nil
}

// answerRaw accepts the query and copies the content to the caller.
func answerRaw(q *routing.IncomingQuery, content io.Reader) error {
	conn := q.AcceptRaw()
	defer conn.Close()

	if content == nil {
		return nil
	}

	_, err := io.Copy(conn, content)

	return err
}

// vfsInfo returns the facts about a VFS for vfs.statfs and vfs.volumes. A limit of 0 means no limit. The root is
// not an entry. The usage and the limits are those of the identity over all its VFSes; the VFS fields are this
// VFS's own usage and the identity's count of VFSes and VFS limit.
//
// A cleared root is computed and stored at once, without tokens, as folderObjectID does.
//
// why: Root, the usage, the limits and the count are read in one transaction under the VFS lock, so they describe
// one state.
// note: a caller must not hold the lock of the VFS, nor be inside a transaction.
func (mod *Module) vfsInfo(vol *dbVolume) (*vfsapi.Info, error) {
	info := &vfsapi.Info{VFS: vol.Identity, Name: astral.String8(vol.Name)}

	unlock := mod.lockCompute(vol.ID)
	defer unlock()

	var plan *dirPlan

	err := mod.runLockedTx(vol.ID, func(tx *DB) error {
		root, err := tx.findEntry(vol.RootID)
		if err != nil {
			return err
		}

		if plan, err = planFolder(tx, vol.ID, root, 0); err != nil {
			return err
		}
		info.Root = plan.ID

		return mod.fillVolumeState(tx, vol.ID, info)
	})
	if err != nil {
		return nil, err
	}

	mod.storePlanLogged(plan)

	return info, nil
}
