package messaging

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
	"gorm.io/gorm"
)

// storeErrorsTableExists answers whether the store still holds a table.
func storeErrorsTableExists(t *testing.T, db *DB, table string) bool {
	t.Helper()

	var n int64
	err := db.Raw("SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&n).Error
	if err != nil {
		t.Fatalf("sqlite_master: %v", err)
	}
	return n > 0
}

// storeErrorsDrop removes a table from the store, which is how a statement
// against it is made to fail.
func storeErrorsDrop(t *testing.T, db *DB, table string) {
	t.Helper()

	if err := db.Exec("DROP TABLE " + table).Error; err != nil {
		t.Fatalf("drop %v: %v", table, err)
	}
}

// storeErrorsClosed is a store whose connection pool is closed, so every
// statement against it fails.
func storeErrorsClosed(t *testing.T) *DB {
	t.Helper()

	db := testDB(t)
	pool, err := db.DB.DB()
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	if err = pool.Close(); err != nil {
		t.Fatalf("close pool: %v", err)
	}
	return db
}

// A statement that fails ends the run: the ones before it took effect, and the
// ones after it never ran.
func TestExecAllStopsAtTheFirstFailingStatement(t *testing.T) {
	db := testDB(t)

	err := execAll(db.DB, []string{
		"CREATE TABLE store_errors_a(x)",
		"NOT SQL",
		"CREATE TABLE store_errors_b(x)",
	})
	if err == nil {
		t.Fatal("execAll: nil error for a statement that is not SQL")
	}
	if !storeErrorsTableExists(t, db, "store_errors_a") {
		t.Error("the statement before the failure did not run")
	}
	if storeErrorsTableExists(t, db, "store_errors_b") {
		t.Error("the statement after the failure ran")
	}
}

// Migrate answers the store's error, from either of its two runs, rather than
// starting a module over a schema it did not create.
func TestMigrateOverAClosedStoreReturnsTheError(t *testing.T) {
	db := storeErrorsClosed(t)

	if err := db.Migrate(); err == nil {
		t.Fatal("migrate: nil error over a closed store")
	}
}

// The second run is the messages table and its indexes. A store that took the
// mailboxes DDL and refuses the next statement is the case the first run's
// check cannot reach.
func TestMigrateReturnsTheErrorOfTheMessagesRun(t *testing.T) {
	db := testDB(t)
	storeErrorsDrop(t, db, tableMessages)

	// why a decoy table: CREATE TABLE IF NOT EXISTS leaves it as it is, so the
	// index statements that follow name columns it lacks and are the ones to fail,
	// after the mailboxes run has succeeded.
	if err := db.Exec("CREATE TABLE " + tableMessages + "(x)").Error; err != nil {
		t.Fatalf("create decoy: %v", err)
	}

	if err := db.Migrate(); err == nil {
		t.Fatal("migrate: nil error over a messages table without the module's columns")
	}
}

// A failed mail delete leaves the row: the answer is the store's error, not
// "no such mailbox", and the index still names the mailbox.
func TestDeleteMailboxReturnsTheErrorOfTheMailDelete(t *testing.T) {
	mod := testMessagingModule(t)
	id := astral.GenerateIdentity()
	if err := mod.db.CreateMailbox(id, &astral.ObjectID{}, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("create mailbox: %v", err)
	}
	storeErrorsDrop(t, mod.db, tableMessages)

	err := mod.db.DeleteMailbox(id)
	if err == nil {
		t.Fatal("delete: nil error without a messages table")
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("delete: %v reads as an absent mailbox", err)
	}
	if _, err = mod.db.FindMailbox(id); err != nil {
		t.Errorf("find after failed delete: %v, want the row", err)
	}
}

// A failed row delete takes the mail delete down with it: the two writes are one
// act, and the owner keeps what it held.
func TestDeleteMailboxRollsBackTheMailWhenTheRowDeleteFails(t *testing.T) {
	mod := testMessagingModule(t)
	owner, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	for range 2 {
		mustInsertInbox(t, mod, &messaging.StoredMessage{
			ID: messaging.NewMessageID(), Sender: other, Recipient: owner, Content: "kept",
		})
	}
	storeErrorsDrop(t, mod.db, tableMailboxes)

	if err := mod.db.DeleteMailbox(owner); err == nil {
		t.Fatal("delete: nil error without a mailboxes table")
	}
	if n := countOwned(t, mod.db, owner); n != 2 {
		t.Errorf("owned rows after a failed delete = %v, want 2", n)
	}
}
