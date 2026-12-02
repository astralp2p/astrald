package vfs

import (
	"errors"
	"testing"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

func dbErrorsExec(t *testing.T, db *DB, sql string) {
	t.Helper()

	if err := db.Exec(sql).Error; err != nil {
		t.Fatalf("%v: %v", sql, err)
	}
}

func dbErrorsNoteCount(t *testing.T, db *DB) int64 {
	t.Helper()

	var n int64
	if err := db.Model(&dbReplacedDirectory{}).Count(&n).Error; err != nil {
		t.Fatalf("count notes: %v", err)
	}

	return n
}

func dbErrorsLastDirGen(t *testing.T, db *DB) int64 {
	t.Helper()

	var rows []dbDirGen
	if err := db.Find(&rows).Error; err != nil {
		t.Fatalf("read dir gens: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("dir gen rows %d, want 1", len(rows))
	}

	return rows[0].Last
}

// note: the folder holds a cached ObjectID, so a clear or a delete of it notes that ObjectID as replaced.
func dbErrorsCachedFolder(t *testing.T, mod *Module, vol *dbVolume) (*dbEntry, astral.ObjectID) {
	t.Helper()

	folder := addFolder(t, mod, vol, vol.RootID, "d")
	cached := contentID("a cached directory")
	if err := mod.db.Model(folder).Update("object_id", &cached).Error; err != nil {
		t.Fatalf("cache folder ID: %v", err)
	}

	return folder, cached
}

func dbErrorsMustFind(t *testing.T, db *DB, rowID int64) *dbEntry {
	t.Helper()

	row, err := db.findEntry(rowID)
	if err != nil {
		t.Fatalf("findEntry(%d): %v", rowID, err)
	}

	return row
}

func TestFindEntryUnknownRowIsNotFound(t *testing.T) {
	mod := testModule(t)

	row, err := mod.db.findEntry(999999)
	if !errors.Is(err, vfsapi.ErrNotFound) {
		t.Fatalf("err = %v, want %v", err, vfsapi.ErrNotFound)
	}
	if row != nil {
		t.Fatalf("row = %+v, want nil", row)
	}
}

func TestFindEntryReturnsQueryError(t *testing.T) {
	mod := testModule(t)
	dbErrorsExec(t, mod.db, "DROP TABLE vfs__entries")

	row, err := mod.db.findEntry(1)
	if err == nil || errors.Is(err, vfsapi.ErrNotFound) {
		t.Fatalf("err = %v, want the query error", err)
	}
	if row != nil {
		t.Fatalf("row = %+v, want nil", row)
	}
}

func TestInsertEntryWithoutDirGenFails(t *testing.T) {
	mod := testModule(t)
	vol := createVFS(t, mod, astral.GenerateIdentity())
	dbErrorsExec(t, mod.db, "DELETE FROM vfs__dir_gens")

	err := mod.db.insertEntry(&dbEntry{VFS: vol.Identity, ParentID: vol.RootID, Name: "x", ModTime: testModTime})
	if !errors.Is(err, errNoDirGen) {
		t.Fatalf("err = %v, want %v", err, errNoDirGen)
	}

	var n int64
	if err := mod.db.Model(&dbEntry{}).Where("name = ?", "x").Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Fatalf("%d rows named x, want 0", n)
	}
}

func TestNextDirGenWithoutRowFails(t *testing.T) {
	mod := testModule(t)
	dbErrorsExec(t, mod.db, "DELETE FROM vfs__dir_gens")

	gen, err := mod.db.nextDirGen()
	if !errors.Is(err, errNoDirGen) || gen != 0 {
		t.Fatalf("nextDirGen = (%d, %v), want (0, %v)", gen, err, errNoDirGen)
	}
}

func TestNextDirGenCountsUp(t *testing.T) {
	mod := testModule(t)

	first, err := mod.db.nextDirGen()
	if err != nil {
		t.Fatalf("first nextDirGen: %v", err)
	}
	second, err := mod.db.nextDirGen()
	if err != nil {
		t.Fatalf("second nextDirGen: %v", err)
	}
	if second != first+1 {
		t.Fatalf("nextDirGen gave %d then %d, want n then n+1", first, second)
	}
}

func TestNextDirGenReturnsQueryError(t *testing.T) {
	mod := testModule(t)
	dbErrorsExec(t, mod.db, "DROP TABLE vfs__dir_gens")

	gen, err := mod.db.nextDirGen()
	if err == nil || errors.Is(err, errNoDirGen) || gen != 0 {
		t.Fatalf("nextDirGen = (%d, %v), want 0 and the query error", gen, err)
	}
}

// why: SQLite refuses to rename a column to the name of an existing column, so migrate stops at renameEntryLimit.
func TestMigrateFailsWhenEntryAndInodeLimitBothExist(t *testing.T) {
	mod := testModule(t)
	dbErrorsExec(t, mod.db, "DROP TABLE vfs__volumes")
	dbErrorsExec(t, mod.db, "CREATE TABLE vfs__volumes (id integer PRIMARY KEY, identity text NOT NULL UNIQUE, "+
		"root_id integer NOT NULL, byte_limit integer NOT NULL, entry_limit integer NOT NULL, "+
		"inode_limit integer NOT NULL)")

	if err := mod.db.migrate(); err == nil {
		t.Fatal("migrate succeeded, want the rename error")
	}

	m := mod.db.Migrator()
	if !m.HasColumn(&dbVolume{}, "entry_limit") || !m.HasColumn(&dbVolume{}, "inode_limit") {
		t.Fatal("the failed migrate changed the columns of vfs__volumes")
	}
}

func TestDBDeleteSubtreeRollsBackOnNoteError(t *testing.T) {
	mod := testModule(t)
	vol := createVFS(t, mod, astral.GenerateIdentity())
	file := addFile(t, mod, vol, vol.RootID, "a", "abc")

	var deleteErr error
	err := mod.db.inTx(func(tx *DB) error {
		dbErrorsExec(t, tx, "DROP TABLE vfs__replaced_directories")
		deleteErr = tx.deleteSubtree(file.ID, 1)
		return deleteErr
	})
	if deleteErr == nil || err == nil {
		t.Fatalf("deleteSubtree = %v, inTx = %v; want both to fail", deleteErr, err)
	}

	dbErrorsMustFind(t, mod.db, file.ID)
	if !mod.db.Migrator().HasTable(&dbReplacedDirectory{}) {
		t.Fatal("the rollback left vfs__replaced_directories dropped")
	}
}

func TestClearFolderIDsWithoutDirGenRollsBack(t *testing.T) {
	mod := testModule(t)
	vol := createVFS(t, mod, astral.GenerateIdentity())
	folder, cached := dbErrorsCachedFolder(t, mod, vol)
	last := dbErrorsLastDirGen(t, mod.db)

	var clearErr error
	var notedInTx int64
	err := mod.db.inTx(func(tx *DB) error {
		dbErrorsExec(t, tx, "DELETE FROM vfs__dir_gens")
		clearErr = tx.clearFolderIDs(folder.ID, 1)
		notedInTx = dbErrorsNoteCount(t, tx)
		return clearErr
	})
	if !errors.Is(clearErr, errNoDirGen) || !errors.Is(err, errNoDirGen) {
		t.Fatalf("clearFolderIDs = %v, inTx = %v; want both %v", clearErr, err, errNoDirGen)
	}
	// why: a note exists inside the transaction, so zero notes after the rollback proves the rollback undid it.
	if notedInTx != 1 {
		t.Fatalf("notes inside the transaction %d, want 1", notedInTx)
	}

	row := dbErrorsMustFind(t, mod.db, folder.ID)
	if row.ObjectID == nil || !row.ObjectID.IsEqual(&cached) {
		t.Fatalf("folder ObjectID %v after the rollback, want %v", row.ObjectID, cached)
	}
	if n := dbErrorsNoteCount(t, mod.db); n != 0 {
		t.Fatalf("notes after the rollback %d, want 0", n)
	}
	if got := dbErrorsLastDirGen(t, mod.db); got != last {
		t.Fatalf("last dir gen %d after the rollback, want %d", got, last)
	}
}

func TestClearFolderIDsRollsBackOnNoteError(t *testing.T) {
	mod := testModule(t)
	vol := createVFS(t, mod, astral.GenerateIdentity())
	folder, cached := dbErrorsCachedFolder(t, mod, vol)
	last := dbErrorsLastDirGen(t, mod.db)

	var clearErr error
	err := mod.db.inTx(func(tx *DB) error {
		dbErrorsExec(t, tx, "DROP TABLE vfs__replaced_directories")
		clearErr = tx.clearFolderIDs(folder.ID, 1)
		return clearErr
	})
	if clearErr == nil || errors.Is(clearErr, errNoDirGen) || err == nil {
		t.Fatalf("clearFolderIDs = %v, inTx = %v; want both to fail with the note error", clearErr, err)
	}

	row := dbErrorsMustFind(t, mod.db, folder.ID)
	if row.ObjectID == nil || !row.ObjectID.IsEqual(&cached) {
		t.Fatalf("folder ObjectID %v after the rollback, want %v", row.ObjectID, cached)
	}
	if got := dbErrorsLastDirGen(t, mod.db); got != last {
		t.Fatalf("last dir gen %d after the rollback, want %d", got, last)
	}
}

func TestChangeDeleteSubtreeRollsBackOnNoteError(t *testing.T) {
	mod := testModule(t)
	vol := createVFS(t, mod, astral.GenerateIdentity())
	folder := addFolder(t, mod, vol, vol.RootID, "d")
	file := addFile(t, mod, vol, folder.ID, "a", "abc")
	before, err := mod.db.measureUsage(vol.Identity)
	if err != nil {
		t.Fatalf("measureUsage: %v", err)
	}

	var deleteErr error
	var foundInTx error
	err = mod.changeVFS(vol, func(c *change) error {
		dbErrorsExec(t, c.tx, "DROP TABLE vfs__replaced_directories")
		deleteErr = c.deleteSubtree(folder.ID)
		_, foundInTx = c.tx.findEntry(folder.ID)
		return deleteErr
	})
	if deleteErr == nil || err == nil {
		t.Fatalf("deleteSubtree = %v, changeVFS = %v; want both to fail", deleteErr, err)
	}
	// note: the note step fails before the delete, so the folder is still there inside the transaction.
	if foundInTx != nil {
		t.Fatalf("folder inside the transaction: %v, want found", foundInTx)
	}

	dbErrorsMustFind(t, mod.db, folder.ID)
	dbErrorsMustFind(t, mod.db, file.ID)
	after, err := mod.db.measureUsage(vol.Identity)
	if err != nil {
		t.Fatalf("measureUsage: %v", err)
	}
	if after != before {
		t.Fatalf("usage %+v after the rollback, want %+v", after, before)
	}
}

func TestChangeDeleteSubtreeRollsBackOnUsageError(t *testing.T) {
	mod := testModule(t)
	vol := createVFS(t, mod, astral.GenerateIdentity())
	folder := addFolder(t, mod, vol, vol.RootID, "d")
	file := addFile(t, mod, vol, folder.ID, "a", "abc")
	// why: a file outside the subtree holds the same content, so dropContent never calls addUsage and only the
	// row count update can fail.
	addFile(t, mod, vol, vol.RootID, "b", "abc")
	before, err := mod.db.measureUsage(vol.Identity)
	if err != nil {
		t.Fatalf("measureUsage: %v", err)
	}

	var deleteErr error
	var foundInTx error
	err = mod.changeVFS(vol, func(c *change) error {
		dbErrorsExec(t, c.tx, "DROP TABLE vfs__volumes")
		deleteErr = c.deleteSubtree(folder.ID)
		_, foundInTx = c.tx.findEntry(folder.ID)
		return deleteErr
	})
	if deleteErr == nil || err == nil {
		t.Fatalf("deleteSubtree = %v, changeVFS = %v; want both to fail", deleteErr, err)
	}
	// note: the rows are gone inside the transaction, so the error comes from addUsage, after the delete.
	if !errors.Is(foundInTx, vfsapi.ErrNotFound) {
		t.Fatalf("folder inside the transaction: %v, want %v", foundInTx, vfsapi.ErrNotFound)
	}

	dbErrorsMustFind(t, mod.db, folder.ID)
	dbErrorsMustFind(t, mod.db, file.ID)
	after, err := mod.db.measureUsage(vol.Identity)
	if err != nil {
		t.Fatalf("measureUsage: %v", err)
	}
	if after != before {
		t.Fatalf("usage %+v after the rollback, want %+v", after, before)
	}
}
