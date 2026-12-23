package fs

import (
	"errors"
	"slices"
	"testing"

	"gorm.io/gorm"
)

// TestDBFindByObjectIDSkipsInvalidatedAndSoftDeleted: only a valid, live row of the object is returned.
func TestDBFindByObjectIDSkipsInvalidatedAndSoftDeleted(t *testing.T) {
	db := testLocalFilesDB(t)
	id := resolveString(t, "a")
	other := resolveString(t, "b")
	indexPath(t, db, "/a", id, 1)
	indexPath(t, db, "/b", id, 1)
	indexPath(t, db, "/c", id, 1)
	indexPath(t, db, "/d", other, 1)

	if err := db.InvalidatePath("/b"); err != nil {
		t.Fatalf("InvalidatePath: %v", err)
	}
	if err := db.SoftDeletePaths([]string{"/c"}); err != nil {
		t.Fatalf("SoftDeletePaths: %v", err)
	}

	rows, err := db.FindByObjectID(id)
	if err != nil {
		t.Fatalf("FindByObjectID: %v", err)
	}
	if len(rows) != 1 || rows[0].Path != "/a" {
		t.Fatalf("FindByObjectID: got %d rows %v, want only /a", len(rows), rows)
	}
}

// TestDBFindByObjectIDUnknownObject: an object with no row yields no rows and no error.
func TestDBFindByObjectIDUnknownObject(t *testing.T) {
	db := testLocalFilesDB(t)
	indexPath(t, db, "/a", resolveString(t, "a"), 1)

	rows, err := db.FindByObjectID(resolveString(t, "unknown"))
	if err != nil {
		t.Fatalf("FindByObjectID: %v", err)
	}
	if len(rows) != 0 {
		t.Errorf("FindByObjectID: got %d rows, want none", len(rows))
	}
}

// TestDBValidatePathRevivesSoftDeletedRow: ValidatePath clears deleted_at, stamps updated_at and leaves other paths alone.
func TestDBValidatePathRevivesSoftDeletedRow(t *testing.T) {
	db := testLocalFilesDB(t)
	id := resolveString(t, "a")
	indexPath(t, db, "/a", id, 1)
	indexPath(t, db, "/b", id, 1)

	// note: InvalidatePaths clears deleted_at, so the soft delete comes last.
	if err := db.InvalidatePaths([]string{"/a", "/b"}); err != nil {
		t.Fatalf("InvalidatePaths: %v", err)
	}
	if err := db.SoftDeletePaths([]string{"/a", "/b"}); err != nil {
		t.Fatalf("SoftDeletePaths: %v", err)
	}
	if _, err := db.FindByPath("/a"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("FindByPath before ValidatePath: got %v, want gorm.ErrRecordNotFound", err)
	}

	if err := db.ValidatePath("/a"); err != nil {
		t.Fatalf("ValidatePath: %v", err)
	}

	row, err := db.FindByPath("/a")
	if err != nil {
		t.Fatalf("FindByPath after ValidatePath: %v", err)
	}
	if row.DeletedAt != nil {
		t.Errorf("DeletedAt: got %v, want nil", row.DeletedAt)
	}
	if row.UpdatedAt <= 0 {
		t.Errorf("UpdatedAt: got %d, want > 0", row.UpdatedAt)
	}
	if _, err := db.FindByPath("/b"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("FindByPath(\"/b\"): got %v, want gorm.ErrRecordNotFound", err)
	}
}

// TestDBInvalidatePathMarksOnlyThatPath: the invalidated path is the only one EachInvalidatedPath yields.
func TestDBInvalidatePathMarksOnlyThatPath(t *testing.T) {
	db := testLocalFilesDB(t)
	id := resolveString(t, "a")
	indexPath(t, db, "/a", id, 1)
	indexPath(t, db, "/b", id, 1)

	if got := eachInvalidatedPath(t, db); len(got) != 0 {
		t.Fatalf("EachInvalidatedPath before: got %v, want none", got)
	}

	if err := db.InvalidatePath("/a"); err != nil {
		t.Fatalf("InvalidatePath: %v", err)
	}

	if got := eachInvalidatedPath(t, db); !slices.Equal(got, []string{"/a"}) {
		t.Errorf("EachInvalidatedPath: got %v, want [/a]", got)
	}
}

// TestDBEmptyPathListsAreNoOps: SoftDeletePaths(nil) and ValidatePaths(empty) change no row.
func TestDBEmptyPathListsAreNoOps(t *testing.T) {
	db := testLocalFilesDB(t)
	id := resolveString(t, "a")
	indexPath(t, db, "/a", id, 1)
	indexPath(t, db, "/b", id, 1)
	if err := db.InvalidatePath("/b"); err != nil {
		t.Fatalf("InvalidatePath: %v", err)
	}

	if err := db.SoftDeletePaths(nil); err != nil {
		t.Errorf("SoftDeletePaths(nil): got %v, want nil", err)
	}
	if err := db.ValidatePaths([]string{}); err != nil {
		t.Errorf("ValidatePaths([]): got %v, want nil", err)
	}

	if got := eachPath(t, db, ""); !slices.Equal(got, []string{"/a", "/b"}) {
		t.Errorf("EachPath: got %v, want [/a /b]", got)
	}
	if got := eachInvalidatedPath(t, db); !slices.Equal(got, []string{"/b"}) {
		t.Errorf("EachInvalidatedPath: got %v, want [/b]", got)
	}
}
