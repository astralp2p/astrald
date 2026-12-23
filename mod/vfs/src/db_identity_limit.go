package vfs

import (
	"github.com/astralp2p/astral-go/astral"
	vfsmod "github.com/astralp2p/astrald/mod/vfs"
	"gorm.io/gorm/clause"
)

// dbIdentityLimit is the limits of one identity that vfs.set_quota set. They cover all the VFSes of the identity
// together. A null column follows the config, so a limit that vfs.set_quota never set keeps following it; an
// identity without a row follows the config in all three.
type dbIdentityLimit struct {
	ID         int64            `gorm:"primaryKey"`
	Identity   *astral.Identity `gorm:"uniqueIndex;not null"`
	ByteLimit  *int64           // 0 means no limit; null follows Config.ByteLimit
	InodeLimit *int64           // 0 means no limit; null follows Config.InodeLimit
	VFSLimit   *int64           // 0 means no limit; null follows Config.VFSLimit
}

func (dbIdentityLimit) TableName() string { return vfsmod.DBPrefix + "identity_limits" }

// identityLimits is the limits of one identity in effect; 0 means no limit.
type identityLimits struct {
	Bytes  uint64
	Inodes uint64
	VFSes  uint64
}

// limitUpdate is the limits vfs.set_quota sets. A nil field leaves that limit as it is.
type limitUpdate struct {
	Bytes  *uint64
	Inodes *uint64
	VFSes  *uint64
}

// findIdentityLimits returns the limits of an identity in effect: each limit vfs.set_quota set, and the one of def
// for each it never set.
func (db *DB) findIdentityLimits(id *astral.Identity, def identityLimits) (identityLimits, error) {
	var rows []dbIdentityLimit

	err := db.Where("identity = ?", id).Limit(1).Find(&rows).Error
	switch {
	case err != nil:
		return identityLimits{}, err
	case len(rows) == 0:
		return def, nil
	}

	limits := def
	if v := rows[0].ByteLimit; v != nil {
		limits.Bytes = uint64(*v)
	}
	if v := rows[0].InodeLimit; v != nil {
		limits.Inodes = uint64(*v)
	}
	if v := rows[0].VFSLimit; v != nil {
		limits.VFSes = uint64(*v)
	}

	return limits, nil
}

// setIdentityLimits writes the limits of an identity that u gives and leaves the others as they are. An identity
// without a row gets one, with null in each limit u leaves out.
func (db *DB) setIdentityLimits(id *astral.Identity, u limitUpdate) error {
	row := &dbIdentityLimit{Identity: id}
	var columns []string

	for _, f := range []struct {
		value  *uint64
		column **int64
		name   string
	}{
		{u.Bytes, &row.ByteLimit, "byte_limit"},
		{u.Inodes, &row.InodeLimit, "inode_limit"},
		{u.VFSes, &row.VFSLimit, "vfs_limit"},
	} {
		if f.value == nil {
			continue
		}
		v := limitColumn(*f.value)
		*f.column = &v
		columns = append(columns, f.name)
	}

	conflict := clause.OnConflict{Columns: []clause.Column{{Name: "identity"}}}
	if len(columns) == 0 {
		conflict.DoNothing = true
	} else {
		conflict.DoUpdates = clause.AssignmentColumns(columns)
	}

	return db.Clauses(conflict).Create(row).Error
}

// measureIdentityUsage returns the usage of an identity: the sums of the stored usage of its VFSes. Content held
// by two VFSes counts in each.
func (db *DB) measureIdentityUsage(id *astral.Identity) (vfsUsage, error) {
	var sums []struct {
		Bytes  int64
		Inodes int64
	}

	err := db.Model(&dbVolume{}).
		Select("COALESCE(SUM(bytes), 0) AS bytes, COALESCE(SUM(inodes), 0) AS inodes").
		Where("identity = ?", id).
		Scan(&sums).Error
	if err != nil || len(sums) == 0 {
		return vfsUsage{}, err
	}

	return vfsUsage{Bytes: uint64(sums[0].Bytes), Inodes: uint64(sums[0].Inodes)}, nil
}

// countVolumes returns the number of VFSes of an identity, whatever their names.
func (db *DB) countVolumes(id *astral.Identity) (uint64, error) {
	var n int64

	err := db.Model(&dbVolume{}).Where("identity = ?", id).Count(&n).Error

	return uint64(n), err
}
