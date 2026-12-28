package apphost

import (
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/apphost"
)

// dbTokenDeletion records that an access token of Identity was deleted, last at
// DeletedAt. While it exists, apphost.register issues Identity no token.
type dbTokenDeletion struct {
	Identity  *astral.Identity `gorm:"primaryKey"`
	DeletedAt time.Time        `gorm:"index"`
}

func (dbTokenDeletion) TableName() string {
	return apphost.DBPrefix + "token_deletions"
}
