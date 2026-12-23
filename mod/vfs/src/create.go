package vfs

import (
	"errors"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// CreateVFS creates the VFS of an identity named name, and its root folder. A VFS that exists is left as it is. An
// empty name names vfsapi.DefaultName.
//
// Any non-zero identity is accepted, the node's included. The zero identity is refused with
// vfsapi.ErrNotPermitted, a name that breaks the rules with vfsapi.ErrInvalidName, and a new VFS of an identity
// that holds as many VFSes as its VFS limit with vfsapi.ErrNoVFSesLeft.
//
// note: Load creates the default VFS of the node, so it exists before any module runs. mod/user keeps SwarmState
// in it: https://wiki.satforge.dev/doc/keep-swarmstate-in-moduser-stored-in-the-nodes-own-vfs-DQgEzBmGb6
func (mod *Module) CreateVFS(id *astral.Identity, name string) error {
	if id.IsZero() {
		return vfsapi.ErrNotPermitted
	}
	if name == "" {
		name = vfsapi.DefaultName
	}
	if err := vfsapi.ValidateVFSName(name); err != nil {
		return err
	}

	vol, err := mod.insertVolume(id, name)
	if err != nil || vol == nil {
		return err
	}

	// note: a new root is cleared, so a new VFS is pending.
	// why under the lock: the scheduler drops a VFS under its lock (settle), so a note is taken under it too.
	unlock := mod.lockVFS(vol.ID)
	defer unlock()

	mod.sched.noteChange(vol.ID, mod.clock.Now())

	return nil
}

// insertVolume inserts the VFS of an identity named name, with its root, and returns it. A VFS that exists answers
// nil and counts nothing. A new VFS of an identity that already holds as many VFSes as its VFS limit, when the
// limit is above 0, answers vfsapi.ErrNoVFSesLeft and inserts nothing.
//
// why no lock: the lock of a VFS is keyed by its volume ID, which exists only once the row does. The check, the
// count and the insert run in one transaction, and the unique index on the identity and the name refuses a second
// row.
func (mod *Module) insertVolume(id *astral.Identity, name string) (vol *dbVolume, err error) {
	err = mod.db.inTx(func(tx *DB) error {
		_, err := tx.findVolume(id, name)
		switch {
		case err == nil:
			return nil
		case !errors.Is(err, vfsapi.ErrNoSuchVFS):
			return err
		}

		if err = tx.checkVolumeRoom(id, mod.config.identityLimits()); err != nil {
			return err
		}

		vol, err = tx.createVolume(id, name)

		return err
	})
	if err == nil {
		return vol, nil
	}

	// why: an insert that lost to a concurrent create of the same VFS fails on the unique index; the VFS exists.
	if _, findErr := mod.db.findVolume(id, name); findErr == nil {
		return nil, nil
	}

	return nil, err
}

// checkVolumeRoom refuses a new VFS of an identity that holds as many VFSes as its VFS limit with
// vfsapi.ErrNoVFSesLeft. A VFS limit of 0 means no limit.
//
// why: a limit below the count is accepted (vfs.set_quota); it refuses new VFSes and removes none.
func (db *DB) checkVolumeRoom(id *astral.Identity, defaults identityLimits) error {
	limits, err := db.findIdentityLimits(id, defaults)
	if err != nil || limits.VFSes == 0 {
		return err
	}

	count, err := db.countVolumes(id)
	switch {
	case err != nil:
		return err
	case count >= limits.VFSes:
		return vfsapi.ErrNoVFSesLeft
	}

	return nil
}

// lookupVolume returns the VFS of an identity named name. A name that breaks the rules answers
// vfsapi.ErrInvalidName, and a VFS that does not exist vfsapi.ErrNoSuchVFS.
func (mod *Module) lookupVolume(id *astral.Identity, name string) (*dbVolume, error) {
	if err := vfsapi.ValidateVFSName(name); err != nil {
		return nil, err
	}

	return mod.db.findVolume(id, name)
}
