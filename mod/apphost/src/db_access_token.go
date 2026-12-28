package apphost

import (
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/apphost"
)

type dbAccessToken struct {
	Identity  *astral.Identity `gorm:"index"`
	Token     string           `gorm:"uniqueIndex"`
	ExpiresAt time.Time        `gorm:"index"`
}

func (dbAccessToken) TableName() string {
	return apphost.DBPrefix + "access_tokens"
}

// accessToken is the access token the row stores.
func (t *dbAccessToken) accessToken() *apphostapi.AccessToken {
	return &apphostapi.AccessToken{
		Identity:  t.Identity,
		Token:     astral.String8(t.Token),
		ExpiresAt: astral.Time(t.ExpiresAt),
	}
}
