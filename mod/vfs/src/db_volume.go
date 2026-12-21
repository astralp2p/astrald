package vfs

import (
	"math"

	"github.com/astralp2p/astral-go/astral"
	vfsmod "github.com/astralp2p/astrald/mod/vfs"
)

// dbVolume is one VFS. The pair of Identity and Name names it at the edge; ID is the internal key that every
// lock, row and pending compute of the VFS uses.
//
// why: the name has binary collation, so two names are the same only when their bytes are.
type dbVolume struct {
	ID         int64            `gorm:"primaryKey"`
	Identity   *astral.Identity `gorm:"not null;uniqueIndex:idx_vfs__volumes_identity_name,priority:1"`
	Name       string           `gorm:"type:text collate binary;not null;uniqueIndex:idx_vfs__volumes_identity_name,priority:2"`
	RootID     int64            `gorm:"not null"`            // the root row in vfs__entries
	ByteLimit  int64            `gorm:"not null"`            // 0 means no limit
	InodeLimit int64            `gorm:"not null"`            // 0 means no limit
	Evaluator  string           `gorm:"not null;default:''"` // the evaluator's endpoint; empty means none

	// Bytes and Inodes are the usage of the VFS, kept by every change in its transaction (usage.go).
	Bytes  int64 `gorm:"not null;default:0"`
	Inodes int64 `gorm:"not null;default:0"`
}

func (dbVolume) TableName() string { return vfsmod.DBPrefix + "volumes" }

// byteLimit returns the byte limit; 0 means no limit.
func (v *dbVolume) byteLimit() uint64 { return uint64(v.ByteLimit) }

// inodeLimit returns the inode limit; 0 means no limit.
func (v *dbVolume) inodeLimit() uint64 { return uint64(v.InodeLimit) }

// limitColumn converts a limit for the database.
//
// why: the sql driver refuses a uint64 with the high bit set.
// note: a limit above math.MaxInt64 is stored as math.MaxInt64, about 9 exabytes.
func limitColumn(limit uint64) int64 {
	return int64(min(limit, math.MaxInt64))
}
