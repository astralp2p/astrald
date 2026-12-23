package objects

import (
	"errors"
	"fmt"
	"testing"
	"time"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/resources"
	"gorm.io/gorm"
)

// loaderFakeAssets is an assets.Assets that answers only LoadYAML and Database; every other method
// panics on the embedded nil interface.
type loaderFakeAssets struct {
	assets.Assets
	loadYAML func(name string, out interface{}) error
	db       *gorm.DB
	names    []string
}

func (a *loaderFakeAssets) LoadYAML(name string, out interface{}) error {
	a.names = append(a.names, name)
	if a.loadYAML == nil {
		return resources.ErrNotFound
	}
	return a.loadYAML(name, out)
}

func (a *loaderFakeAssets) Database() *gorm.DB { return a.db }

// newLoaderFakeAssets returns fake assets that serve an in-memory database and the given LoadYAML.
func newLoaderFakeAssets(t *testing.T, loadYAML func(string, interface{}) error) *loaderFakeAssets {
	t.Helper()

	gdb, err := gorm.Open(assets.SQLiteDialector(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	// note: an sqlite :memory: database is per connection; one connection keeps every call on the same database.
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })

	return &loaderFakeAssets{loadYAML: loadYAML, db: gdb}
}

// loadObjectsModule runs Loader.Load against the assets and returns the module it built.
func loadObjectsModule(t *testing.T, a assets.Assets) *Module {
	t.Helper()

	node := &identityNode{id: astral.GenerateIdentity()}
	m, err := Loader{}.Load(node, a, log.New(node.id))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	mod, ok := m.(*Module)
	if !ok {
		t.Fatalf("Load returned %T; want *Module", m)
	}
	return mod
}

// TestLoaderLoad_ReturnsTheConfigError: a config that fails to load aborts Load with that error.
func TestLoaderLoad_ReturnsTheConfigError(t *testing.T) {
	bad := errors.New("bad yaml")
	a := newLoaderFakeAssets(t, func(string, interface{}) error { return bad })
	node := &identityNode{id: astral.GenerateIdentity()}

	m, err := Loader{}.Load(node, a, log.New(node.id))

	if m != nil || !errors.Is(err, bad) {
		t.Fatalf("Load = (%v, %v); want (nil, %v)", m, err, bad)
	}
}

// TestLoaderLoad_MissingConfigKeepsTheDefaults: a missing config file is no error and leaves the defaults.
func TestLoaderLoad_MissingConfigKeepsTheDefaults(t *testing.T) {
	a := newLoaderFakeAssets(t, func(string, interface{}) error {
		return fmt.Errorf("read objects.yaml: %w", resources.ErrNotFound)
	})

	mod := loadObjectsModule(t, a)

	if mod.config != defaultConfig {
		t.Fatalf("config = %+v; want the defaults %+v", mod.config, defaultConfig)
	}
	if len(a.names) != 1 || a.names[0] != objectsapi.ModuleName {
		t.Fatalf("LoadYAML names = %v; want [%v]", a.names, objectsapi.ModuleName)
	}
}

// TestLoaderLoad_RegistersTheDefaultRepositories: Load registers the default groups and leaves,
// the module as its own finder, and a migrated database.
func TestLoaderLoad_RegistersTheDefaultRepositories(t *testing.T) {
	a := newLoaderFakeAssets(t, nil)

	mod := loadObjectsModule(t, a)

	for _, name := range []string{
		objectsapi.RepoMain, objectsapi.RepoDevice, objectsapi.RepoLocal,
		objectsapi.RepoMemory, "mem0", objectsapi.RepoSystem,
	} {
		if mod.GetRepository(name) == nil {
			t.Errorf("repository %v is not registered", name)
		}
	}
	if mod.System() == nil {
		t.Error("System() is nil")
	}
	if n := mod.finders.Count(); n != 1 {
		t.Errorf("finders.Count() = %v; want 1", n)
	}
	if !a.db.Migrator().HasTable(&dbTracking{}) {
		t.Error("the tracking table is not migrated")
	}
}

// TestLoaderLoad_ConfigFromYAML: the values the config file sets reach the module config.
func TestLoaderLoad_ConfigFromYAML(t *testing.T) {
	a := newLoaderFakeAssets(t, func(_ string, out interface{}) error {
		cfg, ok := out.(*Config)
		if !ok {
			return fmt.Errorf("out is %T; want *Config", out)
		}
		cfg.PurgeUntouched = 48 * time.Hour
		return nil
	})

	mod := loadObjectsModule(t, a)

	if mod.config.PurgeUntouched != 48*time.Hour {
		t.Fatalf("PurgeUntouched = %v; want 48h", mod.config.PurgeUntouched)
	}
	if mod.config.PurgeFloor != defaultConfig.PurgeFloor {
		t.Fatalf("PurgeFloor = %v; want the default %v", mod.config.PurgeFloor, defaultConfig.PurgeFloor)
	}
}

// TestLoaderLoad_ReturnsTheMigrationError: a database that cannot migrate aborts Load.
func TestLoaderLoad_ReturnsTheMigrationError(t *testing.T) {
	a := newLoaderFakeAssets(t, nil)
	sqlDB, err := a.db.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	node := &identityNode{id: astral.GenerateIdentity()}

	m, err := Loader{}.Load(node, a, log.New(node.id))

	if m != nil || err == nil {
		t.Fatalf("Load = (%v, %v); want (nil, an error)", m, err)
	}
}
