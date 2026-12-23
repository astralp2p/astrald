package fs

import (
	"errors"
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/fs"
	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

// lookupModule returns a module whose node is the returned identity, over an in-memory index.
func lookupModule(t *testing.T) (*Module, *astral.Identity) {
	t.Helper()

	db := testLocalFilesDB(t)
	sqlDB, err := db.DB.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	// why: each connection to :memory: opens its own empty database.
	sqlDB.SetMaxOpenConns(1)

	nodeID := astral.GenerateIdentity()
	return &Module{db: db, node: testNode{id: nodeID}, log: log.New(nodeID)}, nodeID
}

func lookupDeviceCtx() *astral.Context {
	return astral.NewContext(nil).WithZone(astral.ZoneDevice)
}

func lookupSearchResults(t *testing.T, ch <-chan *objects.SearchResult) []*objects.SearchResult {
	t.Helper()

	var results []*objects.SearchResult
	for r := range ch {
		results = append(results, r)
	}
	return results
}

func TestDescribeObjectRefusesNonDeviceZone(t *testing.T) {
	mod, _ := lookupModule(t)
	ctx := astral.NewContext(nil).WithZone(astral.ZoneNetwork | astral.ZoneVirtual)

	ch, err := mod.DescribeObject(ctx, resolveString(t, "a"))
	if !errors.Is(err, astral.ErrZoneExcluded) {
		t.Errorf("DescribeObject: got err %v, want astral.ErrZoneExcluded", err)
	}
	if ch != nil {
		t.Errorf("DescribeObject: got a channel, want nil")
	}
}

func TestDescribeObjectListsValidLocations(t *testing.T) {
	mod, nodeID := lookupModule(t)
	id := resolveString(t, "a")
	indexPath(t, mod.db, "/a", id, 1)
	indexPath(t, mod.db, "/b", id, 1)
	indexPath(t, mod.db, "/c", id, 1)
	if err := mod.db.InvalidatePath("/c"); err != nil {
		t.Fatalf("InvalidatePath: %v", err)
	}

	ch, err := mod.DescribeObject(lookupDeviceCtx(), id)
	if err != nil {
		t.Fatalf("DescribeObject: %v", err)
	}

	var paths []string
	for d := range ch {
		if !d.SourceID.IsEqual(nodeID) {
			t.Errorf("SourceID: got %v, want %v", d.SourceID, nodeID)
		}
		if *d.ObjectID != *id {
			t.Errorf("ObjectID: got %v, want %v", d.ObjectID, id)
		}
		loc, ok := d.Data.(*fs.FileLocation)
		if !ok {
			t.Fatalf("Data: got %T, want *fs.FileLocation", d.Data)
		}
		if !loc.NodeID.IsEqual(nodeID) {
			t.Errorf("NodeID: got %v, want %v", loc.NodeID, nodeID)
		}
		paths = append(paths, string(loc.Path))
	}
	slices.Sort(paths)
	if want := []string{"/a", "/b"}; !slices.Equal(paths, want) {
		t.Errorf("paths: got %v, want %v", paths, want)
	}
}

func TestDescribeObjectUnknownObjectClosesEmpty(t *testing.T) {
	mod, _ := lookupModule(t)

	ch, err := mod.DescribeObject(lookupDeviceCtx(), resolveString(t, "unknown"))
	if err != nil {
		t.Fatalf("DescribeObject: %v", err)
	}
	if d, ok := <-ch; ok {
		t.Errorf("channel: got descriptor %v, want closed and empty", d)
	}
}

func TestDescribeObjectReportsDBError(t *testing.T) {
	mod, _ := lookupModule(t)
	sqlDB, err := mod.db.DB.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	ch, err := mod.DescribeObject(lookupDeviceCtx(), resolveString(t, "a"))
	if err == nil {
		t.Errorf("DescribeObject on a closed db: got nil error, want an error")
	}
	if ch != nil {
		t.Errorf("DescribeObject on a closed db: got a channel, want nil")
	}
}

func TestSearchObjectRefusesNonDeviceZone(t *testing.T) {
	mod, _ := lookupModule(t)
	ctx := astral.NewContext(nil).WithZone(astral.ZoneNetwork | astral.ZoneVirtual)

	ch, err := mod.SearchObject(ctx, objects.SearchQuery{Query: "a"})
	if !errors.Is(err, astral.ErrZoneExcluded) {
		t.Errorf("SearchObject: got err %v, want astral.ErrZoneExcluded", err)
	}
	if ch != nil {
		t.Errorf("SearchObject: got a channel, want nil")
	}
}

func TestSearchObjectTags(t *testing.T) {
	genre := objects.QueryTag{Name: "genre", Mod: objects.TagModRequire, Value: "rock"}
	path := objects.QueryTag{Name: "path", Mod: objects.TagModRequire, Value: "x"}
	optionalGenre := objects.QueryTag{Name: "genre", Mod: objects.TagModOptional, Value: "rock"}

	tests := []struct {
		name    string
		tags    []objects.QueryTag
		wantErr error
	}{
		{"required unknown tag", []objects.QueryTag{genre}, objects.NewErrTagUnsupported("genre")},
		{"no tags", nil, nil},
		{"required path tag", []objects.QueryTag{path}, nil},
		{"optional unknown tag", []objects.QueryTag{optionalGenre}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mod, _ := lookupModule(t)

			ch, err := mod.SearchObject(lookupDeviceCtx(), objects.SearchQuery{Query: "a", Tags: tc.tags})
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Errorf("SearchObject: got err %v, want %v", err, tc.wantErr)
				}
				if ch != nil {
					t.Errorf("SearchObject: got a channel, want nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("SearchObject: %v", err)
			}
			lookupSearchResults(t, ch)
		})
	}
}

func TestSearchObjectMatchesPathCaseInsensitively(t *testing.T) {
	mod, nodeID := lookupModule(t)
	hashed := resolveString(t, "a")
	indexPath(t, mod.db, "/data/Music/a.mp3", hashed, 1)
	indexPath(t, mod.db, "/data/music/b.mp3", resolveString(t, "b"), 1)
	indexPath(t, mod.db, "/data/other/c.mp3", resolveString(t, "c"), 1)
	// why: a row without a hash names no object, so the search skips it.
	if err := mod.db.Create(&dbLocalFile{Path: "/data/music/nohash.mp3", UpdatedAt: 1}).Error; err != nil {
		t.Fatalf("create unhashed row: %v", err)
	}
	if err := mod.db.SoftDeletePaths([]string{"/data/music/b.mp3"}); err != nil {
		t.Fatalf("SoftDeletePaths: %v", err)
	}

	ch, err := mod.SearchObject(lookupDeviceCtx(), objects.SearchQuery{Query: "MuSiC"})
	if err != nil {
		t.Fatalf("SearchObject: %v", err)
	}

	results := lookupSearchResults(t, ch)
	if len(results) != 1 {
		t.Fatalf("results: got %d, want 1", len(results))
	}
	if *results[0].ObjectID != *hashed {
		t.Errorf("ObjectID: got %v, want %v", results[0].ObjectID, hashed)
	}
	if !results[0].SourceID.IsEqual(nodeID) {
		t.Errorf("SourceID: got %v, want %v", results[0].SourceID, nodeID)
	}
}

func TestSearchObjectClosesEmptyOnDBError(t *testing.T) {
	mod, _ := lookupModule(t)
	sqlDB, err := mod.db.DB.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	ch, err := mod.SearchObject(lookupDeviceCtx(), objects.SearchQuery{Query: "a"})
	if err != nil {
		t.Fatalf("SearchObject: %v", err)
	}
	if results := lookupSearchResults(t, ch); len(results) != 0 {
		t.Errorf("results: got %d, want none", len(results))
	}
}
