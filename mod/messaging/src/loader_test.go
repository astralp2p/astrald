package messaging

import (
	"errors"
	"testing"

	"gorm.io/gorm"
)

// loaderAssets is testAssets with a config file that fails to load.
//
// note: the embedded testAssets answers every other call.
type loaderAssets struct {
	testAssets
	yamlErr error
}

func (a loaderAssets) LoadYAML(name string, out interface{}) error {
	if a.yamlErr != nil {
		return a.yamlErr
	}
	return a.testAssets.LoadYAML(name, out)
}

// A config file that exists and cannot be read is not the same as no config
// file: the module does not start on defaults the operator did not choose.
func TestLoadReturnsTheErrorOfAConfigThatFailsToLoad(t *testing.T) {
	want := errors.New("bad yaml")
	assets := loaderAssets{testAssets: testAssets{db: testDB(t).DB}, yamlErr: want}

	mod, err := Loader{}.Load(nil, assets, testLogger())
	if !errors.Is(err, want) {
		t.Fatalf("load error = %v, want %v", err, want)
	}
	if mod != nil {
		t.Errorf("load returned a module with its error: %v", mod)
	}
}

// A store that cannot be migrated stops the load: the module never runs over a
// schema it did not create.
func TestLoadReturnsTheMigrationError(t *testing.T) {
	db := testDB(t)
	want := errors.New("migration refused")

	// note: Migrate only executes statements and the index read only queries, so a
	// raw callback fails the migration and leaves the index read working. An error
	// that Load took from anywhere else cannot be the sentinel.
	err := db.Callback().Raw().Before("gorm:raw").Register("loader_test:fail_migrate", func(tx *gorm.DB) {
		_ = tx.AddError(want)
	})
	if err != nil {
		t.Fatalf("register callback: %v", err)
	}

	mod, err := Loader{}.Load(nil, testAssets{db: db.DB}, testLogger())
	if !errors.Is(err, want) {
		t.Fatalf("load error = %v, want %v", err, want)
	}
	if mod != nil {
		t.Errorf("load returned a module with its error: %v", mod)
	}
}

// A hosting index that cannot be read stops the load: the in-memory mirror
// would otherwise start empty and route as if no mailbox were hosted.
func TestLoadReturnsTheErrorOfAHostingIndexThatCannotBeRead(t *testing.T) {
	db := testDB(t)
	want := errors.New("index unreadable")

	// note: a query callback leaves Migrate, which only executes statements,
	// untouched, so the load fails at the index read and nowhere before it.
	err := db.Callback().Query().Before("gorm:query").Register("loader_test:fail", func(tx *gorm.DB) {
		_ = tx.AddError(want)
	})
	if err != nil {
		t.Fatalf("register callback: %v", err)
	}

	mod, err := Loader{}.Load(nil, testAssets{db: db.DB}, testLogger())
	if !errors.Is(err, want) {
		t.Fatalf("load error = %v, want %v", err, want)
	}
	if mod != nil {
		t.Errorf("load returned a module with its error: %v", mod)
	}
}
