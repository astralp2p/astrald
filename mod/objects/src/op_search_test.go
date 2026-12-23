package objects

import (
	"errors"
	"sync"
	"testing"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/dir"
)

// opLookupDir resolves names from a fixed table and answers an error for any other name.
// note: the embedded nil interface panics on any other method, which asserts that the ops resolve sources and nothing else.
type opLookupDir struct {
	dir.Module
	names map[string]*astral.Identity
}

func (d *opLookupDir) ResolveIdentity(name string) (*astral.Identity, error) {
	if id, ok := d.names[name]; ok {
		return id, nil
	}
	return nil, errors.New("unknown")
}

// opLookupSearcher answers SearchObject with results and keeps the zone of every context it was asked with.
type opLookupSearcher struct {
	results []*objectsapi.SearchResult

	mu    sync.Mutex
	zones []astral.Zone
}

func (s *opLookupSearcher) SearchObject(ctx *astral.Context, _ objectsapi.SearchQuery) (<-chan *objectsapi.SearchResult, error) {
	s.mu.Lock()
	s.zones = append(s.zones, ctx.Zone())
	s.mu.Unlock()

	out := make(chan *objectsapi.SearchResult, len(s.results))
	for _, r := range s.results {
		out <- r
	}
	close(out)
	return out, nil
}

func (s *opLookupSearcher) asked() []astral.Zone {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]astral.Zone(nil), s.zones...)
}

// opLookupResult is a search result for id from a fresh source.
func opLookupResult(id *astral.ObjectID) *objectsapi.SearchResult {
	return &objectsapi.SearchResult{SourceID: astral.GenerateIdentity(), ObjectID: id}
}

// opLookupErrorText fails unless replies hold exactly one error_message, and returns its text.
func opLookupErrorText(t *testing.T, replies []astral.Object) string {
	t.Helper()

	return only[*astral.ErrorMessage](t, replies).Error()
}

// opLookupEOS fails unless o is an EOS.
func opLookupEOS(t *testing.T, o astral.Object) {
	t.Helper()

	if o.ObjectType() != (&astral.EOS{}).ObjectType() {
		t.Fatalf("answered %v; want an EOS", o)
	}
}

func TestOpSearch_UnknownRepoAnswersNotFound(t *testing.T) {
	f := newOpFixture(t)

	got := opLookupErrorText(t, call(t, f.mod.OpSearch, "objects.search?q=anything&repo=missing"))
	if got != "repository not found" {
		t.Fatalf("answered %q; want %q", got, "repository not found")
	}
}

func TestOpSearch_UnresolvedSourceAnswersError(t *testing.T) {
	f := newOpFixture(t)
	f.mod.Dir = &opLookupDir{}
	searcher := &opLookupSearcher{}
	if err := f.mod.AddSearcher(searcher); err != nil {
		t.Fatalf("add searcher: %v", err)
	}

	got := opLookupErrorText(t, call(t, f.mod.OpSearch, "objects.search?q=anything&sources=bad"))
	if got != "unknown" {
		t.Fatalf("answered %q; want %q", got, "unknown")
	}
	if n := len(searcher.asked()); n != 0 {
		t.Fatalf("searcher was asked %d times after the source failed to resolve; want 0", n)
	}
}

func TestOpSearch_DeduplicatesAcrossSearchers(t *testing.T) {
	f := newOpFixture(t)
	id := &astral.ObjectID{Size: 4, Hash: [32]byte{1}}
	for range 2 {
		if err := f.mod.AddSearcher(&opLookupSearcher{results: []*objectsapi.SearchResult{opLookupResult(id)}}); err != nil {
			t.Fatalf("add searcher: %v", err)
		}
	}

	got := streamed[*objectsapi.SearchResult](t, call(t, f.mod.OpSearch, "objects.search?q=anything"))
	if !got.ObjectID.IsEqual(id) {
		t.Fatalf("answered %v; want object %v", got.ObjectID, id)
	}
}

func TestOpSearch_RepoKeepsOnlyContainedObjects(t *testing.T) {
	f := newOpFixture(t)
	inNamed := f.storeIn(t, "named", []byte("in named"))
	inMain := f.storeIn(t, "main", []byte("in main"))

	searcher := &opLookupSearcher{results: []*objectsapi.SearchResult{opLookupResult(inMain)}}
	if err := f.mod.AddSearcher(searcher); err != nil {
		t.Fatalf("add searcher: %v", err)
	}

	replies := call(t, f.mod.OpSearch, "objects.search?q=anything&repo=named")
	if len(replies) != 1 {
		t.Fatalf("answered %v; want only an EOS for an object stored only in main", replies)
	}
	opLookupEOS(t, replies[0])

	other := &opLookupSearcher{results: []*objectsapi.SearchResult{opLookupResult(inMain), opLookupResult(inNamed)}}
	if err := f.mod.AddSearcher(other); err != nil {
		t.Fatalf("add searcher: %v", err)
	}

	got := streamed[*objectsapi.SearchResult](t, call(t, f.mod.OpSearch, "objects.search?q=anything&repo=named"))
	if !got.ObjectID.IsEqual(inNamed) {
		t.Fatalf("answered %v; want only the object stored in named, %v", got.ObjectID, inNamed)
	}
}

func TestOpSearch_SourcesOnlySkipsRegisteredSearchers(t *testing.T) {
	f := newOpFixture(t)
	self := f.mod.node.Identity()
	f.mod.Dir = &opLookupDir{names: map[string]*astral.Identity{"self": self}}

	searcher := &opLookupSearcher{results: []*objectsapi.SearchResult{opLookupResult(&astral.ObjectID{Size: 1, Hash: [32]byte{2}})}}
	if err := f.mod.AddSearcher(searcher); err != nil {
		t.Fatalf("add searcher: %v", err)
	}

	// note: a source naming this node is never queried, so the op answers with no results and no network.
	replies := call(t, f.mod.OpSearch, "objects.search?q=anything&sources=self,self&sources_only=true")
	if len(replies) != 1 {
		t.Fatalf("answered %v; want only an EOS", replies)
	}
	opLookupEOS(t, replies[0])
	if n := len(searcher.asked()); n != 0 {
		t.Fatalf("registered searcher was asked %d times with sources_only set; want 0", n)
	}
}

func TestOpSearch_NetworkOriginExcludesNetworkZone(t *testing.T) {
	cases := []struct {
		name        string
		origin      string
		wantNetwork bool
	}{
		{"local", astral.OriginLocal, true},
		{"network", astral.OriginNetwork, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newOpFixture(t)
			searcher := &opLookupSearcher{}
			if err := f.mod.AddSearcher(searcher); err != nil {
				t.Fatalf("add searcher: %v", err)
			}

			w := &bufferWriter{closed: make(chan struct{})}
			if err := routeFrom(t, f.mod.OpSearch, astral.GenerateIdentity(), tc.origin, "objects.search?q=anything", w); err != nil {
				t.Fatalf("route: %v", err)
			}
			replies := decodeReplies(t, awaitReply(t, w))
			if len(replies) != 1 {
				t.Fatalf("answered %v; want only an EOS", replies)
			}

			zones := searcher.asked()
			if len(zones) != 1 {
				t.Fatalf("searcher was asked %d times; want 1", len(zones))
			}
			if got := zones[0].Is(astral.ZoneNetwork); got != tc.wantNetwork {
				t.Fatalf("searcher context zone %v has network = %v; want %v", zones[0], got, tc.wantNetwork)
			}
		})
	}
}
