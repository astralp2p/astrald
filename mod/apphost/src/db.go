package apphost

import (
	"time"

	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/apphost"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// why: every time this DB writes or compares is UTC. The sqlite drivers store a
// datetime as text that SQL compares as a string, so a local time sorts wrong
// against a UTC one, across an autumn DST change, and after a host zone change.
type DB struct {
	*gorm.DB
}

func (db *DB) CreateAccessToken(identity *astral.Identity, d astral.Duration) (token *dbAccessToken, err error) {
	var expiresAt = (astral.Time)(time.Now().UTC().Add(time.Duration(d)))

	value, err := randomString(32)
	if err != nil {
		return nil, err
	}

	token = &dbAccessToken{
		Identity:  identity,
		Token:     value,
		ExpiresAt: time.Time(expiresAt),
	}

	err = db.Create(token).Error

	return
}

func (db *DB) ListAccessTokens() (list []dbAccessToken, _ error) {
	return list, db.Find(&list).Error
}

// FindAccessToken returns the unexpired access token row for token.
// Expired rows are invisible here — authentication treats them as absent —
// but remain listable until deleted.
func (db *DB) FindAccessToken(token string) (at *dbAccessToken, err error) {
	err = db.
		Where("token = ?", token).
		Where("expires_at > ?", time.Now().UTC()).
		First(&at).Error
	return
}

// DeleteAccessToken removes an access token so it no longer authenticates.
// Returns gorm.ErrRecordNotFound when no row matches.
//
// note: it records no deletion. Prepare replaces the tokens of the config with
// it, which revokes none.
func (db *DB) DeleteAccessToken(token string) error {
	tx := db.
		Where("token = ?", token).
		Delete(&dbAccessToken{})
	if tx.Error != nil {
		return tx.Error
	}
	if tx.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// RevokeAccessToken deletes token as DeleteAccessToken does, and records the
// deletion for its identity, so CreateRegistrationToken refuses the identity.
// It drops the records older than a registration request stays open.
//
// why drop them: a nonce re-attaches to a request until the request's Timeout,
// at most userapi.RequestTimeout after it was filed, and the app and its tokens
// are younger than the request.
func (db *DB) RevokeAccessToken(token string) error {
	return db.Transaction(func(gtx *gorm.DB) error {
		tx, now := &DB{gtx}, time.Now().UTC()

		var row dbAccessToken
		if err := tx.Where("token = ?", token).First(&row).Error; err != nil {
			return err
		}
		if err := tx.DeleteAccessToken(token); err != nil {
			return err
		}
		if err := tx.Where("deleted_at < ?", now.Add(-userapi.RequestTimeout)).Delete(&dbTokenDeletion{}).Error; err != nil {
			return err
		}
		return tx.Save(&dbTokenDeletion{Identity: row.Identity, DeletedAt: now}).Error
	})
}

// CreateRegistrationToken creates an access token of app as CreateAccessToken
// does, and returns apphost.ErrRegistrationDeclined, with no token created,
// once a token of app was revoked.
//
// why the token before the check: the insert takes the write lock of the
// database, so no RevokeAccessToken commits between the check and the commit.
func (db *DB) CreateRegistrationToken(app *astral.Identity, d astral.Duration) (token *dbAccessToken, err error) {
	err = db.Transaction(func(gtx *gorm.DB) error {
		tx := &DB{gtx}
		if token, err = tx.CreateAccessToken(app, d); err != nil {
			return err
		}

		var revoked int64
		if err := tx.Model(&dbTokenDeletion{}).Where("identity = ?", app).Count(&revoked).Error; err != nil {
			return err
		}
		if revoked > 0 {
			return apphost.ErrRegistrationDeclined
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return token, nil
}

// DeleteAccessTokens removes every access token row issued for identity,
// expired rows included. Matching no row is not an error.
func (db *DB) DeleteAccessTokens(identity *astral.Identity) error {
	return db.Where("identity = ?", identity).Delete(&dbAccessToken{}).Error
}

// HoldObject records that appID wants objectID retained.
// A nil duration creates a permanent hold; a non-nil duration sets an expiry.
// A re-hold of an already-held object updates the existing hold: a permanent
// hold always wins, otherwise the later expiry wins, so a shorter re-hold never
// shortens a hold and a lapsed hold is renewed.
func (db *DB) HoldObject(appID *astral.Identity, objectID *astral.ObjectID, duration *astral.Duration) error {
	// note: apps may hold object IDs before this node has fetched the object.
	row := &dbObjectHold{AppID: appID, ObjectID: objectID, CreatedAt: time.Now().UTC()}
	if duration != nil {
		until := time.Now().UTC().Add(time.Duration(*duration))
		row.HoldUntil = &until
	}
	// note: hold_until is UTC text, so MAX compares it in time order.
	return db.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "app_id"}, {Name: "object_id"}},
		DoUpdates: clause.Assignments(map[string]any{
			"hold_until": gorm.Expr("CASE WHEN hold_until IS NULL OR excluded.hold_until IS NULL THEN NULL ELSE MAX(hold_until, excluded.hold_until) END"),
		}),
	}).Create(row).Error
}

func (db *DB) UnholdObject(appID *astral.Identity, objectID *astral.ObjectID) error {
	return db.
		Where("app_id = ? AND object_id = ?", appID, objectID).
		Delete(&dbObjectHold{}).
		Error
}

// ListHeldObjects returns only the non-expired holds for appID.
func (db *DB) ListHeldObjects(appID *astral.Identity) (list []*dbObjectHold, err error) {
	err = db.
		Where("app_id = ?", appID).
		Where("(hold_until IS NULL OR hold_until > ?)", time.Now().UTC()).
		Find(&list).
		Error
	return
}

// ObjectHeld reports whether any app currently holds objectID (expired holds are excluded).
func (db *DB) ObjectHeld(objectID *astral.ObjectID) (held bool, err error) {
	err = db.
		Model(&dbObjectHold{}).
		Where("object_id = ?", objectID).
		Where("(hold_until IS NULL OR hold_until > ?)", time.Now().UTC()).
		Select("count(*) > 0").
		First(&held).
		Error
	return
}
