package vfs

import (
	"testing"

	"github.com/astralp2p/astral-go/astral"
)

// evaluatorIdentity is dbIdentity as the versions with VFS evaluators declared it.
type evaluatorIdentity struct {
	ID         int64            `gorm:"primaryKey"`
	Identity   *astral.Identity `gorm:"uniqueIndex;not null"`
	ByteLimit  *int64
	InodeLimit *int64
	VFSLimit   *int64
	Evaluator  string `gorm:"not null;default:''"`
}

func (evaluatorIdentity) TableName() string { return dbIdentity{}.TableName() }

// TestLimitsWorkOnADatabaseWithEvaluators: a table with the column evaluator migrates, and vfs.set_quota keeps the
// limits of an identity that stored an evaluator and gives a row to one that has none.
func TestLimitsWorkOnADatabaseWithEvaluators(t *testing.T) {
	f := newManageFixture(t)
	db := f.mod.db
	stored, without := astral.GenerateIdentity(), astral.GenerateIdentity()
	inodes := int64(7)

	if err := db.Migrator().DropTable(&dbIdentity{}); err != nil {
		t.Fatalf("drop the table: %v", err)
	}
	if err := db.AutoMigrate(&evaluatorIdentity{}); err != nil {
		t.Fatalf("make the old table: %v", err)
	}
	row := &evaluatorIdentity{Identity: stored, InodeLimit: &inodes, Evaluator: "astral://app:vfs.authorize"}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("store the old row: %v", err)
	}
	if err := db.migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !db.Migrator().HasColumn(&evaluatorIdentity{}, "evaluator") {
		t.Fatal("the migration dropped the old column; the test needs it")
	}

	for id, want := range map[*astral.Identity]identityLimits{
		stored:  {Bytes: 5, Inodes: 7, VFSes: defaultVFSLimit},
		without: {Bytes: 5, Inodes: defaultInodeLimit, VFSes: defaultVFSLimit},
	} {
		manageExpect[*astral.Ack](t, manageOpen(t, f.mod.OpSetQuota, f.user, "vfs.set_quota?vfs="+id.String()+"&bytes=5", ""))
		if got := limitsOf(t, f.mod, id); got != want {
			t.Errorf("limits %+v, want %+v", got, want)
		}
	}
}
