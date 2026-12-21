package assets

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/astralp2p/astrald/resources"
	"gopkg.in/yaml.v2"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var _ Assets = &CoreAssets{}

var dbOpen func(string) gorm.Dialector

// SQLiteDialector returns a gorm dialector for dsn over the sqlite driver of
// this build.
// note: module tests open their databases through it, so a test binary links
// only the driver that the node links.
func SQLiteDialector(dsn string) gorm.Dialector {
	return dbOpen(dsn)
}

// dbSettings is the query part of a database DSN: the concurrency pragmas.
// Set by whichever sqlite build variant is compiled in; the two drivers spell
// their pragmas differently.
//
// why: modules load their dependencies concurrently (core.Modules.
// loadDependencies runs one goroutine per module), so several of them open and
// write the same file at once. Without busy_timeout sqlite fails the loser
// immediately with SQLITE_BUSY instead of waiting, and the module manager
// panics on it — a node that dies at startup roughly one boot in four under
// load. WAL lets readers run while a writer holds the file, which is the
// shape of that contention.
var dbSettings string

const defaultDatabaseName = "astrald"

type CoreAssets struct {
	res resources.Resources
	db  *gorm.DB
}

// NewCoreAssets opens the default database eagerly; fails if it cannot be reached.
func NewCoreAssets(res resources.Resources) (*CoreAssets, error) {
	var err error
	var a = &CoreAssets{
		res: res,
	}

	a.db, err = a.OpenDatabase(defaultDatabaseName)
	if err != nil {
		return nil, err
	}

	return a, nil
}

func (assets *CoreAssets) Res() resources.Resources {
	return assets.res
}

func (assets *CoreAssets) Read(name string) ([]byte, error) {
	return assets.res.Read(name)
}

func (assets *CoreAssets) Write(name string, data []byte) error {
	return assets.res.Write(name, data)
}

func (assets *CoreAssets) ReadData(name string) ([]byte, error) {
	return assets.res.ReadData(name)
}

func (assets *CoreAssets) WriteData(name string, data []byte) error {
	return assets.res.WriteData(name, data)
}

// LoadYAML appends a .yaml suffix to name if missing.
// A decode error, an unknown key included, names the file.
// A missing file returns resources.ErrNotFound.
func (assets *CoreAssets) LoadYAML(name string, out interface{}) error {
	if !strings.HasSuffix(strings.ToLower(name), ".yaml") {
		name = name + ".yaml"
	}

	bytes, err := assets.Res().Read(name)
	if err != nil {
		return err
	}

	if err = yaml.UnmarshalStrict(bytes, out); err != nil {
		return fmt.Errorf("%v: %w", name, err)
	}

	return nil
}

// StoreYAML appends a .yaml suffix to name if missing.
func (assets *CoreAssets) StoreYAML(name string, in interface{}) error {
	if !strings.HasSuffix(strings.ToLower(name), ".yaml") {
		name = name + ".yaml"
	}

	bytes, err := yaml.Marshal(in)
	if err != nil {
		return err
	}

	return assets.Res().Write(name, bytes)
}

func (assets *CoreAssets) Database() *gorm.DB {
	return assets.db
}

// OpenDatabase resolves name to a file path under FileResources or a shared in-memory db under MemResources.
// Appends a .db suffix if missing; errors when the resource backend supports neither.
func (assets *CoreAssets) OpenDatabase(name string) (*gorm.DB, error) {
	if name == "" {
		return nil, errors.New("invalid name")
	}
	if !strings.HasSuffix(name, ".db") {
		name = name + ".db"
	}

	// why: gorm's logger never writes through the astral logger. A query issued
	// while a log entry renders would re-enter Logger.logEntry and self-deadlock
	// on the non-reentrant root mutex, and mod/log renders identities through a
	// database read.
	// note: gorm's own diagnostics are dropped, not redirected.
	var l = logger.Default.LogMode(logger.Silent)

	// why: gorm stamps CreatedAt and UpdatedAt from time.Now().Local() by
	// default, and the sqlite drivers store a datetime as text that SQL compares
	// as a string, so every time a module writes is UTC.
	var cfg = &gorm.Config{
		Logger:  l,
		NowFunc: func() time.Time { return time.Now().UTC() },
	}

	switch res := assets.res.(type) {
	case *resources.FileResources:
		return openFileDatabase(filepath.Join(res.DataRoot(), name), cfg)

	case *resources.MemResources:
		var dbPath = "file::memory:?cache=shared"

		return gorm.Open(
			dbOpen(dbPath),
			cfg,
		)
	}

	return nil, errors.New("database unavailable")
}

// openFileDatabase opens the sqlite file at path through a pool of one connection.
//
// why: connections of one process compete for the file lock, and a waiting
// connection fails with SQLITE_BUSY once busy_timeout runs out. A disk stall
// during startup outlasts the timeout, and the module manager panics on the
// error. With one connection a statement waits for the connection, with no
// timeout.
// note: sqlite admits one writer at a time, so the cap costs only concurrent reads.
func openFileDatabase(path string, cfg *gorm.Config) (*gorm.DB, error) {
	dsn, err := dbDSN(path)
	if err != nil {
		return nil, err
	}

	db, err := gorm.Open(dbOpen(dsn), cfg)
	if err != nil {
		return nil, fmt.Errorf("open database %v: %w", path, err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)

	return db, nil
}
