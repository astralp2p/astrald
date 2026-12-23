package crypto

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/assets"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/resources"
	"gopkg.in/yaml.v2"
	"gorm.io/gorm"
)

// loaderAssets serves the crypto module's config, database and resources from
// memory.
//
// why: the embedded nil interface satisfies assets.Assets without implementing
// it. Any method other than LoadYAML, Database and Res panics, which is the
// assertion that Load reads nothing else.
type loaderAssets struct {
	assets.Assets
	yaml    string
	yamlErr error
	db      *gorm.DB
	res     *resources.MemResources
	names   []string
}

func (a *loaderAssets) LoadYAML(name string, out any) error {
	a.names = append(a.names, name)
	if a.yamlErr != nil {
		return a.yamlErr
	}
	return yaml.Unmarshal([]byte(a.yaml), out)
}

func (a *loaderAssets) Database() *gorm.DB { return a.db }

func (a *loaderAssets) Res() resources.Resources { return a.res }

func newLoaderAssets(t *testing.T) *loaderAssets {
	t.Helper()

	gdb, err := gorm.Open(assets.SQLiteDialector(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("db handle: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })

	return &loaderAssets{yamlErr: resources.ErrNotFound, db: gdb, res: resources.NewMemResources()}
}

func storeNodeKey(t *testing.T, res resources.Resources, obj astral.Object) {
	t.Helper()

	data, err := astral.EncodeBytes(obj, astral.Canonical())
	if err != nil {
		t.Fatalf("encode node key: %v", err)
	}
	if err := res.WriteData("node_key", data); err != nil {
		t.Fatalf("write node_key: %v", err)
	}
}

func TestLoadNodeKeyMissingIsNotFound(t *testing.T) {
	key, err := (&Module{}).loadNodeKey(resources.NewMemResources())

	if !errors.Is(err, resources.ErrNotFound) {
		t.Fatalf("loadNodeKey err = %v; want %v", err, resources.ErrNotFound)
	}
	if key != nil {
		t.Errorf("loadNodeKey = %v; want nil", key)
	}
}

func TestLoadNodeKeyDecodesAPrivateKey(t *testing.T) {
	res := resources.NewMemResources()
	want := secp256k1.New()
	storeNodeKey(t, res, want)

	got, err := (&Module{}).loadNodeKey(res)

	if err != nil {
		t.Fatalf("loadNodeKey err = %v; want nil", err)
	}
	if got == nil || got.Type != want.Type || !reflect.DeepEqual(got.Key, want.Key) {
		t.Errorf("loadNodeKey = %v; want %v", got, want)
	}
}

func TestLoadNodeKeyRejectsAPublicKey(t *testing.T) {
	res := resources.NewMemResources()
	storeNodeKey(t, res, secp256k1.PublicKey(secp256k1.New()))

	key, err := (&Module{}).loadNodeKey(res)

	if err == nil || err.Error() != "invalid node key" {
		t.Fatalf("loadNodeKey err = %v; want \"invalid node key\"", err)
	}
	if key != nil {
		t.Errorf("loadNodeKey = %v; want nil", key)
	}
}

func TestLoadNodeKeyRejectsUndecodableData(t *testing.T) {
	res := resources.NewMemResources()
	if err := res.WriteData("node_key", []byte("junk")); err != nil {
		t.Fatalf("write node_key: %v", err)
	}

	key, err := (&Module{}).loadNodeKey(res)

	if err == nil {
		t.Fatal("loadNodeKey err = nil; want a decode error")
	}
	if key != nil {
		t.Errorf("loadNodeKey = %v; want nil", key)
	}
}

func TestLoaderReturnsAConfigError(t *testing.T) {
	a := newLoaderAssets(t)
	a.yamlErr = errors.New("bad yaml")

	mod, err := Loader{}.Load(nil, a, nil)

	if !errors.Is(err, a.yamlErr) {
		t.Fatalf("Load err = %v; want %v", err, a.yamlErr)
	}
	if mod != nil {
		t.Errorf("Load module = %v; want nil", mod)
	}
}

func TestLoaderBuildsAModuleWithTheNodeKey(t *testing.T) {
	a := newLoaderAssets(t)
	nodeKey := secp256k1.New()
	storeNodeKey(t, a.res, nodeKey)

	loaded, err := Loader{}.Load(nil, a, nil)

	if err != nil {
		t.Fatalf("Load err = %v; want nil", err)
	}
	mod, ok := loaded.(*Module)
	if !ok {
		t.Fatalf("Load module = %T; want *Module", loaded)
	}
	if !reflect.DeepEqual(mod.config, defaultConfig) {
		t.Errorf("config = %+v; want the default %+v", mod.config, defaultConfig)
	}
	if mod.nodeKey == nil || !reflect.DeepEqual(mod.nodeKey.Key, nodeKey.Key) {
		t.Errorf("nodeKey = %v; want %v", mod.nodeKey, nodeKey)
	}
	if mod.db == nil {
		t.Error("db = nil; want the migrated database")
	}
	if want := []string{cryptomod.ModuleName}; !reflect.DeepEqual(a.names, want) {
		t.Errorf("config read from %v; want %v", a.names, want)
	}
}

func TestLoaderAppliesTheConfigFile(t *testing.T) {
	a := newLoaderAssets(t)
	a.yamlErr = nil
	a.yaml = "repos: [alpha]\nsigner_timeout: 90s\n"
	storeNodeKey(t, a.res, secp256k1.New())

	loaded, err := Loader{}.Load(nil, a, nil)

	if err != nil {
		t.Fatalf("Load err = %v; want nil", err)
	}
	mod := loaded.(*Module)
	if want := []string{"alpha"}; !reflect.DeepEqual(mod.config.Repos, want) {
		t.Errorf("Repos = %v; want %v", mod.config.Repos, want)
	}
	if want := 90 * time.Second; mod.config.SignerTimeout != want {
		t.Errorf("SignerTimeout = %v; want %v", mod.config.SignerTimeout, want)
	}
}

func TestLoaderRequiresANodeKey(t *testing.T) {
	a := newLoaderAssets(t)

	mod, err := Loader{}.Load(nil, a, nil)

	if !errors.Is(err, resources.ErrNotFound) {
		t.Fatalf("Load err = %v; want %v", err, resources.ErrNotFound)
	}
	if mod != nil {
		t.Errorf("Load module = %v; want nil", mod)
	}
}

func TestLoaderReportsAnUnusableDatabase(t *testing.T) {
	a := newLoaderAssets(t)
	storeNodeKey(t, a.res, secp256k1.New())

	sqlDB, err := a.db.DB()
	if err != nil {
		t.Fatalf("db handle: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	mod, err := Loader{}.Load(nil, a, nil)

	if err == nil {
		t.Fatal("Load err = nil; want a migration error")
	}
	if mod != nil {
		t.Errorf("Load module = %v; want nil", mod)
	}
}
