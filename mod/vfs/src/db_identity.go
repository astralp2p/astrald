package vfs

import (
	"github.com/astralp2p/astral-go/astral"
	vfsmod "github.com/astralp2p/astrald/mod/vfs"
	"gorm.io/gorm/clause"
)

// dbIdentity is what belongs to one identity and not to one of its VFSes: the limits that vfs.set_quota set, which
// cover all the VFSes of the identity together, and the evaluator that vfs.set_evaluator set, which answers for all
// of them. A null limit follows the config, so a limit that vfs.set_quota never set keeps following it. An identity
// without a row follows the config in all three limits and has no evaluator. The identity needs no VFS.
type dbIdentity struct {
	ID         int64            `gorm:"primaryKey"`
	Identity   *astral.Identity `gorm:"uniqueIndex;not null"`
	ByteLimit  *int64           // 0 means no limit; null follows Config.ByteLimit
	InodeLimit *int64           // 0 means no limit; null follows Config.InodeLimit
	VFSLimit   *int64           // 0 means no limit; null follows Config.VFSLimit
	Evaluator  string           `gorm:"not null;default:''"` // the evaluator's endpoint; empty means none
}

func (dbIdentity) TableName() string { return vfsmod.DBPrefix + "identities" }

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

// findIdentity returns the row of an identity, or an empty row when it has none.
func (db *DB) findIdentity(id *astral.Identity) (*dbIdentity, error) {
	var rows []dbIdentity

	err := db.Where("identity = ?", id).Limit(1).Find(&rows).Error
	switch {
	case err != nil:
		return nil, err
	case len(rows) == 0:
		return &dbIdentity{Identity: id}, nil
	}

	return &rows[0], nil
}

// limits returns the limits of the identity in effect: each limit vfs.set_quota set, and the one of def for each it
// never set.
func (row *dbIdentity) limits(def identityLimits) identityLimits {
	limits := def
	if v := row.ByteLimit; v != nil {
		limits.Bytes = uint64(*v)
	}
	if v := row.InodeLimit; v != nil {
		limits.Inodes = uint64(*v)
	}
	if v := row.VFSLimit; v != nil {
		limits.VFSes = uint64(*v)
	}

	return limits
}

// findIdentityLimits returns the limits of an identity in effect; see dbIdentity.limits.
func (db *DB) findIdentityLimits(id *astral.Identity, def identityLimits) (identityLimits, error) {
	row, err := db.findIdentity(id)
	if err != nil {
		return identityLimits{}, err
	}

	return row.limits(def), nil
}

// setIdentityLimits writes the limits of an identity that u gives and leaves the others as they are. An identity
// without a row gets one, with null in each limit u leaves out.
func (db *DB) setIdentityLimits(id *astral.Identity, u limitUpdate) error {
	row := &dbIdentity{Identity: id}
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

	return db.upsertIdentity(row, columns)
}

// setIdentityEvaluator writes the evaluator endpoint of an identity and leaves its limits as they are. An empty
// endpoint clears it. An identity without a row gets one, with null limits.
func (db *DB) setIdentityEvaluator(id *astral.Identity, endpoint string) error {
	return db.upsertIdentity(&dbIdentity{Identity: id, Evaluator: endpoint}, []string{"evaluator"})
}

// upsertIdentity inserts row when its identity has none, or else writes the columns of row named in columns and
// leaves the others as they are.
func (db *DB) upsertIdentity(row *dbIdentity, columns []string) error {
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
