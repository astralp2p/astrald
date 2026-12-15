package apphost

import (
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/apphost"
	"gorm.io/gorm/clause"
)

// How an app received the outcome of an app request it filed.
const (
	viaStream   = "stream"   // on its apphost.request_approval stream
	viaPoll     = "poll"     // on an apphost.request_outcome stream
	viaCallback = "callback" // by apphost.request_answered (deliveries)
)

// dbRequestDelivery records that this node delivered the outcome of an app
// request to its app, which acked it. A request has at most one row: the
// first delivery.
//
// why not in SwarmState: delivery is between this host and its app; no other
// member reads it, and the grow-only set would keep it for good (child 5
// design).
type dbRequestDelivery struct {
	RequestID   *astral.ObjectID `gorm:"primaryKey"`
	App         *astral.Identity `gorm:"index"`
	Outcome     string           // approved | declined | expired
	Via         string           // stream | poll | callback
	DeliveredAt time.Time        // UTC
}

func (dbRequestDelivery) TableName() string {
	return apphost.DBPrefix + "request_deliveries"
}

// RecordDelivery records that app acked outcome of the app request id via
// via, now. A request delivered before keeps its first row.
func (db *DB) RecordDelivery(id *astral.ObjectID, app *astral.Identity, outcome apphostapi.RequestOutcome, via string) error {
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&dbRequestDelivery{
		RequestID:   id,
		App:         app,
		Outcome:     outcome.String(),
		Via:         via,
		DeliveredAt: time.Now().UTC(),
	}).Error
}

// RequestDelivered reports whether this node recorded a delivery of the
// outcome of the app request id.
func (db *DB) RequestDelivered(id *astral.ObjectID) (bool, error) {
	var n int64
	err := db.Model(&dbRequestDelivery{}).Where("request_id = ?", id).Count(&n).Error
	return n > 0, err
}
