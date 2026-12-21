package vfs

import (
	"github.com/astralp2p/astral-go/astral"
	vfsmod "github.com/astralp2p/astrald/mod/vfs"
	"gorm.io/gorm/clause"
)

// dbIdentityLimit is the cap of one identity over all its VFSes, set by vfs.set_identity_quota. An identity
// without a row has the caps of the config.
type dbIdentityLimit struct {
	ID         int64            `gorm:"primaryKey"`
	Identity   *astral.Identity `gorm:"uniqueIndex;not null"`
	ByteLimit  int64            `gorm:"not null"` // 0 means no cap
	InodeLimit int64            `gorm:"not null"` // 0 means no cap
}

func (dbIdentityLimit) TableName() string { return vfsmod.DBPrefix + "identity_limits" }

// identityLimits is the cap of one identity; 0 means no cap.
type identityLimits struct {
	Bytes  uint64
	Inodes uint64
}

// findIdentityLimits returns the cap of an identity, or def when no cap was set for it.
func (db *DB) findIdentityLimits(id *astral.Identity, def identityLimits) (identityLimits, error) {
	var rows []dbIdentityLimit

	err := db.Where("identity = ?", id).Limit(1).Find(&rows).Error
	switch {
	case err != nil:
		return identityLimits{}, err
	case len(rows) == 0:
		return def, nil
	}

	return identityLimits{Bytes: uint64(rows[0].ByteLimit), Inodes: uint64(rows[0].InodeLimit)}, nil
}

// setIdentityLimits writes the cap of an identity. A cap that exists takes the new values.
func (db *DB) setIdentityLimits(id *astral.Identity, byteLimit, inodeLimit uint64) error {
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "identity"}},
		DoUpdates: clause.AssignmentColumns([]string{"byte_limit", "inode_limit"}),
	}).Create(&dbIdentityLimit{
		Identity:   id,
		ByteLimit:  limitColumn(byteLimit),
		InodeLimit: limitColumn(inodeLimit),
	}).Error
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
