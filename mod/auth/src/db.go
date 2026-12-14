package auth

import (
	"fmt"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type DB struct{ *gorm.DB }

func (db *DB) findActiveContracts(q *contractQuery) ([]*dbContract, error) {
	now := time.Now().UTC()
	gq := db.DB.
		Where("starts_at <= ?", now).
		Where("expires_at > ?", now).
		Where("withdrawn_at IS NULL")

	if q.issuer != nil {
		gq = gq.Where("issuer_id = ?", q.issuer)
	}

	if q.subject != nil {
		gq = gq.Where("subject_id = ?", q.subject)
	}

	if len(q.actions) > 0 {
		gq = gq.
			Joins("JOIN "+authmod.DBPrefix+"contract_permits ON "+authmod.DBPrefix+"contract_permits.object_id = "+authmod.DBPrefix+"contracts.object_id").
			Where(authmod.DBPrefix+"contract_permits.name IN ?", q.actions).
			Distinct(authmod.DBPrefix + "contracts.*")
	}

	var rows []*dbContract
	return rows, gq.Find(&rows).Error
}

func (db *DB) findContractPermits(objectID *astral.ObjectID) ([]*dbContractPermit, error) {
	var rows []*dbContractPermit
	return rows, db.Where("object_id = ?", objectID).Order("id").Find(&rows).Error
}

func (db *DB) contractExists(objectID *astral.ObjectID) bool {
	var row dbContract
	err := db.Where("object_id = ?", objectID).Take(&row).Error
	return err == nil && len(row.IssuerSig) > 0 && len(row.SubjectSig) > 0
}

func (db *DB) activeContractExists(objectID *astral.ObjectID) (exists bool, err error) {
	now := time.Now().UTC()
	err = db.
		Model(&dbContract{}).
		Where("object_id = ?", objectID).
		Where("starts_at <= ?", now).
		Where("expires_at > ?", now).
		Where("withdrawn_at IS NULL").
		Select("count(*) > 0").
		First(&exists).
		Error
	return
}

// holdsContract reports whether a contract from issuer to subject that carries
// a permit named action is indexed, whatever its start, expiry or withdrawal.
func (db *DB) holdsContract(issuer, subject *astral.Identity, action string) (exists bool, err error) {
	permitted := db.DB.
		Model(&dbContractPermit{}).
		Select("object_id").
		Where("name = ?", action)

	err = db.DB.
		Model(&dbContract{}).
		Where("issuer_id = ?", issuer).
		Where("subject_id = ?", subject).
		Where("object_id IN (?)", permitted).
		Select("count(*) > 0").
		First(&exists).
		Error
	return
}

// withdrawContracts marks every unexpired, unwithdrawn contract issued by issuer
// that carries a permit named action, and returns how many it marked.
func (db *DB) withdrawContracts(issuer *astral.Identity, action string) (int64, error) {
	return db.withdrawContractsOf("issuer_id", issuer, action)
}

// withdrawContractsTo marks every unexpired, unwithdrawn contract issued to
// subject that carries a permit named action, and returns how many it marked.
func (db *DB) withdrawContractsTo(subject *astral.Identity, action string) (int64, error) {
	return db.withdrawContractsOf("subject_id", subject, action)
}

// withdrawContractsOf marks every unexpired, unwithdrawn contract whose party
// column, issuer_id or subject_id, names id and that carries a permit named
// action, and returns how many it marked.
func (db *DB) withdrawContractsOf(party string, id *astral.Identity, action string) (int64, error) {
	now := time.Now().UTC()
	permitted := db.DB.
		Model(&dbContractPermit{}).
		Select("object_id").
		Where("name = ?", action)

	res := db.DB.
		Model(&dbContract{}).
		Where(party+" = ?", id).
		Where("expires_at > ?", now).
		Where("withdrawn_at IS NULL").
		Where("object_id IN (?)", permitted).
		Update("withdrawn_at", now)
	return res.RowsAffected, res.Error
}

func (db *DB) storeSignedContract(sc *auth.SignedContract) error {
	objectID, err := astral.ResolveObjectID(sc)
	if err != nil {
		return fmt.Errorf("resolve object id: %w", err)
	}

	issuerSig, err := encodeSignature(sc.IssuerSig)
	if err != nil {
		return fmt.Errorf("encode issuer signature: %w", err)
	}

	subjectSig, err := encodeSignature(sc.SubjectSig)
	if err != nil {
		return fmt.Errorf("encode subject signature: %w", err)
	}

	row := &dbContract{
		ObjectID:   objectID,
		IssuerID:   sc.Issuer,
		SubjectID:  sc.Subject,
		IssuerSig:  issuerSig,
		SubjectSig: subjectSig,
		ExpiresAt:  sc.ExpiresAt.Time(),
		RequestID:  sc.RequestID,
	}
	return db.Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "object_id"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"issuer_id",
				"subject_id",
				"issuer_sig",
				"subject_sig",
				"expires_at",
				"request_id",
			}),
		}).Create(row).Error
		if err != nil {
			return err
		}

		if len(sc.Permits) == 0 {
			return nil
		}

		var count int64
		err = tx.Model(&dbContractPermit{}).Where("object_id = ?", row.ObjectID).Count(&count).Error
		if err != nil {
			return err
		}
		if count > 0 {
			return nil
		}

		for _, p := range sc.Permits {
			permit, err := fromPermit(row.ObjectID, p)
			if err != nil {
				return err
			}
			err = tx.Create(permit).Error
			if err != nil {
				return err
			}
		}
		return nil
	})
}
