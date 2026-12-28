package apphost

import (
	"errors"
	"testing"
	"time"

	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	"gorm.io/gorm"
)

// tokenDeletions returns the recorded token deletions.
func tokenDeletions(t *testing.T, mod *Module) (list []dbTokenDeletion) {
	t.Helper()
	if err := mod.db.Find(&list).Error; err != nil {
		t.Fatalf("list the token deletions: %v", err)
	}
	return list
}

// issuedTo creates an access token of identity and returns its text.
func issuedTo(t *testing.T, mod *Module, identity *astral.Identity) string {
	t.Helper()
	token, err := mod.CreateAccessToken(identity, astral.Duration(time.Hour))
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	return string(token.Token)
}

// TestDeleteAccessTokenRecordsOneDeletionPerIdentity: a second deletion moves
// the time of the record, and an unknown token records nothing.
func TestDeleteAccessTokenRecordsOneDeletionPerIdentity(t *testing.T) {
	mod := &Module{db: &DB{loaderDB(t)}}
	if err := mod.db.migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	app := astral.GenerateIdentity()
	if err := mod.DeleteAccessToken("no-such-token"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("delete an unknown token: %v; want %v", err, gorm.ErrRecordNotFound)
	}

	var last time.Time
	for i := 1; i <= 2; i++ {
		if err := mod.DeleteAccessToken(issuedTo(t, mod, app)); err != nil {
			t.Fatalf("delete #%d: %v", i, err)
		}
		list := tokenDeletions(t, mod)
		if len(list) != 1 || !list[0].Identity.IsEqual(app) || !list[0].DeletedAt.After(last) {
			t.Fatalf("after deletion #%d the records are %v; want one of %v later than %v", i, list, app, last)
		}
		last = list[0].DeletedAt
	}
}

// TestDeleteAccessTokenDropsRecordsNoRequestOutlives: a deletion drops the
// records older than userapi.RequestTimeout and keeps the younger ones.
func TestDeleteAccessTokenDropsRecordsNoRequestOutlives(t *testing.T) {
	mod := hostingRegistrar(t)
	now := time.Now().UTC()
	old, young, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	for identity, age := range map[*astral.Identity]time.Duration{
		old:   userapi.RequestTimeout + time.Minute,
		young: userapi.RequestTimeout - time.Minute,
	} {
		if err := mod.db.Create(&dbTokenDeletion{Identity: identity, DeletedAt: now.Add(-age)}).Error; err != nil {
			t.Fatalf("record a deletion: %v", err)
		}
	}

	if err := mod.DeleteAccessToken(issuedTo(t, mod, app)); err != nil {
		t.Fatalf("delete: %v", err)
	}

	for identity, want := range map[*astral.Identity]error{old: nil, young: apphostmod.ErrRegistrationDeclined, app: apphostmod.ErrRegistrationDeclined} {
		if _, err := mod.issueToken(identity); !errors.Is(err, want) {
			t.Errorf("a registration token answers %v; want %v", err, want)
		}
	}
}

// TestADeletionDuringAReattachIsNotUndone: a deletion that starts after
// CreateRegistrationToken began, and before it inserts the token, ends either
// after the token was issued or with the registration declined.
func TestADeletionDuringAReattachIsNotUndone(t *testing.T) {
	mod := hostingRegistrar(t)
	app := astral.GenerateIdentity()
	held := issuedTo(t, mod, app)

	deleted := make(chan error, 1)
	var before bool
	err := mod.db.Callback().Create().Before("gorm:begin_transaction").Register("delete", func(tx *gorm.DB) {
		if tx.Statement.Table != (dbAccessToken{}).TableName() {
			return
		}
		go func() { deleted <- mod.DeleteAccessToken(held) }()
		select {
		case err := <-deleted:
			before = true
			deleted <- err
		case <-time.After(200 * time.Millisecond):
		}
	})
	if err != nil {
		t.Fatalf("register the callback: %v", err)
	}

	_, issueErr := mod.issueToken(app)

	if err := <-deleted; err != nil {
		t.Fatalf("delete: %v", err)
	}
	if before && issueErr == nil {
		t.Fatal("a token was issued after the deletion")
	}
	if !before && issueErr != nil {
		t.Fatalf("issue before the deletion: %v", issueErr)
	}
	if err := mod.db.Callback().Create().Remove("delete"); err != nil {
		t.Fatalf("remove the callback: %v", err)
	}
	if _, err := mod.issueToken(app); !errors.Is(err, apphostmod.ErrRegistrationDeclined) {
		t.Fatalf("issue after the deletion: %v; want %v", err, apphostmod.ErrRegistrationDeclined)
	}
}
