package apphost

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core/assets"
	"gorm.io/gorm"
)

// failingYAMLAssets answers the module's database and a config file that fails to load.
type failingYAMLAssets struct {
	vfsAssets
	err error
}

func (a failingYAMLAssets) LoadYAML(string, interface{}) error { return a.err }

// loaderDB opens an in-memory database. The returned *sql.DB is closed with the test.
func loaderDB(t *testing.T) *gorm.DB {
	t.Helper()

	gdb, err := gorm.Open(assets.SQLiteDialector(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	// note: every connection to :memory: opens its own database, so the pool holds one.
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	return gdb
}

// TestLoadBuildsTheModuleFromDefaultsAndMigrates: with no config file, Load returns the module with the
// default config, its addresses resolved, and the module's tables present.
func TestLoadBuildsTheModuleFromDefaultsAndMigrates(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	gdb := loaderDB(t)

	loaded, err := Loader{}.Load(&routeRecorder{id: astral.GenerateIdentity()}, vfsAssets{db: gdb}, log.New(nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	mod, ok := loaded.(*Module)
	if !ok {
		t.Fatalf("Load returned %T; want *Module", loaded)
	}

	want := &Module{config: defaultConfig(), log: log.New(nil)}
	want.resolveAddrs()
	if !reflect.DeepEqual(mod.config, want.config) {
		t.Errorf("config = %+v; want the resolved defaults %+v", mod.config, want.config)
	}

	for _, table := range []any{&dbAccessToken{}, &dbObjectHold{}} {
		if !gdb.Migrator().HasTable(table) {
			t.Errorf("table of %T missing after Load", table)
		}
	}
}

func TestLoadReturnsAConfigErrorAndNoModule(t *testing.T) {
	bad := errors.New("bad yaml")
	assets := failingYAMLAssets{vfsAssets: vfsAssets{db: loaderDB(t)}, err: bad}

	loaded, err := Loader{}.Load(&routeRecorder{id: astral.GenerateIdentity()}, assets, log.New(nil))

	if !errors.Is(err, bad) {
		t.Fatalf("Load error = %v; want %v", err, bad)
	}
	if loaded != nil {
		t.Fatalf("Load returned %v with its error; want no module", loaded)
	}
}

func TestLoadReturnsAMigrationErrorAndNoModule(t *testing.T) {
	gdb := loaderDB(t)
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	loaded, err := Loader{}.Load(&routeRecorder{id: astral.GenerateIdentity()}, vfsAssets{db: gdb}, log.New(nil))

	if err == nil {
		t.Fatal("Load succeeded on a closed database")
	}
	if loaded != nil {
		t.Fatalf("Load returned %v with its error; want no module", loaded)
	}
}

// TestLoadRegistersTheOpMethodsOnTheRouter: a query for whoami, routed through the loaded module's router,
// is accepted and answered with the caller.
func TestLoadRegistersTheOpMethodsOnTheRouter(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	node := &routeRecorder{id: astral.GenerateIdentity()}

	loaded, err := Loader{}.Load(node, vfsAssets{db: loaderDB(t)}, log.New(nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	caller := astral.GenerateIdentity()
	w := newRecordingWriter()
	ctx, cancel := astral.NewContext(nil).WithTimeout(runGuard)
	defer cancel()

	if _, err := loaded.(*Module).Router().RouteQuery(ctx, astral.Launch(query.New(caller, node.id, "whoami", nil)), w); err != nil {
		t.Fatalf("route: %v", err)
	}

	select {
	case <-w.closed:
	case <-time.After(runGuard):
		t.Fatal("the op never answered")
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	obj, err := channel.NewReceiver(bytes.NewReader(w.buf.Bytes())).Receive()
	if err != nil {
		t.Fatalf("decode answer: %v", err)
	}
	if id, ok := obj.(*astral.Identity); !ok || !id.IsEqual(caller) {
		t.Fatalf("whoami answered %v; want the caller %v", obj, caller)
	}
}
