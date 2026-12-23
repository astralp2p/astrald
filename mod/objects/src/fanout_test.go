package objects

import (
	"errors"
	"testing"
	"time"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
)

// errFanoutProvider is what a failing fanout fake answers with.
var errFanoutProvider = errors.New("provider failed")

// fanoutDescriber answers DescribeObject with the items it holds, in order, or
// with err.
type fanoutDescriber struct {
	items []*objectsapi.Descriptor
	err   error
}

func (d *fanoutDescriber) DescribeObject(*astral.Context, *astral.ObjectID) (<-chan *objectsapi.Descriptor, error) {
	if d.err != nil {
		return nil, d.err
	}

	out := make(chan *objectsapi.Descriptor, len(d.items))
	for _, item := range d.items {
		out <- item
	}
	close(out)

	return out, nil
}

// fanoutSearcher answers SearchObject with the items it holds, in order, or with
// err.
type fanoutSearcher struct {
	items []*objectsapi.SearchResult
	err   error
}

func (s *fanoutSearcher) SearchObject(*astral.Context, objectsapi.SearchQuery) (<-chan *objectsapi.SearchResult, error) {
	if s.err != nil {
		return nil, s.err
	}

	out := make(chan *objectsapi.SearchResult, len(s.items))
	for _, item := range s.items {
		out <- item
	}
	close(out)

	return out, nil
}

// fanoutFinder answers FindObject with the items it holds, in order, or with err.
type fanoutFinder struct {
	items []*astral.Identity
	err   error
}

func (f *fanoutFinder) FindObject(*astral.Context, *astral.ObjectID) (<-chan *astral.Identity, error) {
	if f.err != nil {
		return nil, f.err
	}

	out := make(chan *astral.Identity, len(f.items))
	for _, item := range f.items {
		out <- item
	}
	close(out)

	return out, nil
}

// fanoutExpiredLease is a lease that ran out long before any test starts.
func fanoutExpiredLease() *externalLease {
	return newExternalLease(time.Unix(0, 0), time.Minute)
}

// fanoutNetworkCtx is a context whose zone permits the network.
func fanoutNetworkCtx() *astral.Context {
	return astral.NewContext(nil).WithZone(astral.ZoneAll)
}

// fanoutDescriptorData returns the string a descriptor carries, or fails.
func fanoutDescriptorData(t *testing.T, d *objectsapi.Descriptor) string {
	t.Helper()

	data, ok := d.Data.(*astral.String8)
	if !ok {
		t.Fatalf("descriptor data is %T, want *astral.String8", d.Data)
	}

	return string(*data)
}

func TestDescribeSourcesOnlySkipsRegisteredDescribers(t *testing.T) {
	f := newExtStreamFixture(t, nil)
	registered := &recordingDescriber{descriptor: &objectsapi.Descriptor{Data: astral.NewString8("a")}}
	if err := f.mod.AddDescriber(registered); err != nil {
		t.Fatalf("AddDescriber: %v", err)
	}

	out, err := f.mod.Describe(astral.NewContext(nil), &objectsapi.Describe{
		ObjectID:    &astral.ObjectID{Size: 1},
		SourcesOnly: true,
	})
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}

	if got := extStreamCollect(t, out); len(got) != 0 {
		t.Fatalf("delivered %d descriptors, want none", len(got))
	}
	if asked := registered.recorded(); len(asked) != 0 {
		t.Fatalf("describer was asked about %v, want no call", asked)
	}
}

func TestDescribeDropsNilDescriptors(t *testing.T) {
	f := newExtStreamFixture(t, nil)
	if err := f.mod.AddDescriber(&fanoutDescriber{items: []*objectsapi.Descriptor{
		nil,
		{Data: astral.NewString8("a")},
	}}); err != nil {
		t.Fatalf("AddDescriber: %v", err)
	}

	out, err := f.mod.Describe(astral.NewContext(nil), &objectsapi.Describe{ObjectID: &astral.ObjectID{Size: 1}})
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}

	got := extStreamCollect(t, out)
	if len(got) != 1 || fanoutDescriptorData(t, got[0]) != "a" {
		t.Fatalf("delivered %v, want only the non-nil descriptor", got)
	}
}

func TestDescribeSurvivesAFailingDescriber(t *testing.T) {
	f := newExtStreamFixture(t, nil)
	if err := f.mod.AddDescriber(&fanoutDescriber{err: errFanoutProvider}); err != nil {
		t.Fatalf("AddDescriber: %v", err)
	}

	out, err := f.mod.Describe(astral.NewContext(nil), &objectsapi.Describe{ObjectID: &astral.ObjectID{Size: 1}})
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}

	if got := extStreamCollect(t, out); len(got) != 0 {
		t.Fatalf("delivered %d descriptors, want none", len(got))
	}
}

func TestDescribeSkipsAnExpiredExternalDescriber(t *testing.T) {
	f := newExtStreamFixture(t, func(s channel.Sender) {
		_ = s.Send(&objectsapi.Descriptor{ObjectID: &astral.ObjectID{Size: 1}, Data: astral.NewString8("a")})
		_ = s.Send(&astral.EOS{})
	})
	if err := f.mod.AddDescriber(f.describer(fanoutExpiredLease())); err != nil {
		t.Fatalf("AddDescriber: %v", err)
	}

	out, err := f.mod.Describe(astral.NewContext(nil), &objectsapi.Describe{ObjectID: &astral.ObjectID{Size: 1}})
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}

	if got := extStreamCollect(t, out); len(got) != 0 {
		t.Fatalf("delivered %d descriptors, want none", len(got))
	}
	if n := len(f.router.routed()); n != 0 {
		t.Fatalf("expired describer's peer was queried %d times, want 0", n)
	}
}

func TestDescribeAsksALiveExternalDescriber(t *testing.T) {
	f := newExtStreamFixture(t, func(s channel.Sender) {
		_ = s.Send(&objectsapi.Descriptor{ObjectID: &astral.ObjectID{Size: 1}, Data: astral.NewString8("a")})
		_ = s.Send(&astral.EOS{})
	})
	if err := f.mod.AddDescriber(f.describer(newExternalLease(time.Now(), time.Hour))); err != nil {
		t.Fatalf("AddDescriber: %v", err)
	}

	out, err := f.mod.Describe(astral.NewContext(nil), &objectsapi.Describe{ObjectID: &astral.ObjectID{Size: 1}})
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}

	got := extStreamCollect(t, out)
	if len(got) != 1 || !got[0].SourceID.IsEqual(f.provider) {
		t.Fatalf("delivered %v, want one descriptor from the live peer %v", got, f.provider)
	}
}

func TestDescribeDoesNotAskTheNodeItself(t *testing.T) {
	f := newExtStreamFixture(t, nil)

	out, err := f.mod.Describe(fanoutNetworkCtx(), &objectsapi.Describe{
		ObjectID:    &astral.ObjectID{Size: 1},
		Sources:     []*astral.Identity{f.mod.node.Identity()},
		SourcesOnly: true,
	})
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}

	if got := extStreamCollect(t, out); len(got) != 0 {
		t.Fatalf("delivered %d descriptors, want none", len(got))
	}
	if n := len(f.router.routed()); n != 0 {
		t.Fatalf("node routed %d queries to itself, want 0", n)
	}
}

func TestDescribeAsksNoSourceOutsideTheNetworkZone(t *testing.T) {
	f := newExtStreamFixture(t, nil)

	out, err := f.mod.Describe(astral.NewContext(nil).WithZone(astral.ZoneDevice|astral.ZoneVirtual), &objectsapi.Describe{
		ObjectID:    &astral.ObjectID{Size: 1},
		Sources:     []*astral.Identity{f.provider},
		SourcesOnly: true,
	})
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}

	if got := extStreamCollect(t, out); len(got) != 0 {
		t.Fatalf("delivered %d descriptors, want none", len(got))
	}
	if n := len(f.router.routed()); n != 0 {
		t.Fatalf("source was queried %d times without the network zone, want 0", n)
	}
}

func TestDescribeDeliversWhatARemoteSourceSends(t *testing.T) {
	f := newExtStreamFixture(t, func(s channel.Sender) {
		_ = s.Send(&objectsapi.Descriptor{ObjectID: &astral.ObjectID{Size: 1}, Data: astral.NewString8("r")})
		_ = s.Send(&astral.EOS{})
	})

	out, err := f.mod.Describe(fanoutNetworkCtx(), &objectsapi.Describe{
		ObjectID:    &astral.ObjectID{Size: 1},
		Sources:     []*astral.Identity{f.provider},
		SourcesOnly: true,
	})
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}

	got := extStreamCollect(t, out)
	if len(got) != 1 || fanoutDescriptorData(t, got[0]) != "r" {
		t.Fatalf("delivered %v, want the remote descriptor", got)
	}

	queries := f.router.routed()
	if len(queries) != 1 {
		t.Fatalf("routed %d queries, want 1", len(queries))
	}
	if !queries[0].Target.IsEqual(f.provider) {
		t.Fatalf("query target %v, want the source %v", queries[0].Target, f.provider)
	}
	if !queries[0].Caller.IsEqual(f.mod.node.Identity()) {
		t.Fatalf("query caller %v, want the node %v", queries[0].Caller, f.mod.node.Identity())
	}
}

func TestDescribeClosesWhenARemoteSourceRefuses(t *testing.T) {
	f := newExtStreamFixture(t, nil)

	out, err := f.mod.Describe(fanoutNetworkCtx(), &objectsapi.Describe{
		ObjectID:    &astral.ObjectID{Size: 1},
		Sources:     []*astral.Identity{f.provider},
		SourcesOnly: true,
	})
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}

	if got := extStreamCollect(t, out); len(got) != 0 {
		t.Fatalf("delivered %d descriptors, want none", len(got))
	}
	if n := len(f.router.routed()); n != 1 {
		t.Fatalf("source was queried %d times, want 1", n)
	}
}

func TestSearchSourcesOnlySkipsRegisteredSearchers(t *testing.T) {
	f := newExtStreamFixture(t, nil)
	if err := f.mod.AddSearcher(&fanoutSearcher{items: []*objectsapi.SearchResult{
		{ObjectID: &astral.ObjectID{Size: 1}},
	}}); err != nil {
		t.Fatalf("AddSearcher: %v", err)
	}

	out, err := f.mod.Search(astral.NewContext(nil), &objectsapi.Search{SourcesOnly: true})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}

	if got := extStreamCollect(t, out); len(got) != 0 {
		t.Fatalf("delivered %d results, want none", len(got))
	}
}

func TestSearchDropsInvalidResults(t *testing.T) {
	f := newExtStreamFixture(t, nil)
	valid := &astral.ObjectID{Size: 7}
	if err := f.mod.AddSearcher(&fanoutSearcher{items: []*objectsapi.SearchResult{
		nil,
		{},
		{ObjectID: &astral.ObjectID{}},
		{ObjectID: valid},
	}}); err != nil {
		t.Fatalf("AddSearcher: %v", err)
	}

	out, err := f.mod.Search(astral.NewContext(nil), &objectsapi.Search{})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}

	got := extStreamCollect(t, out)
	if len(got) != 1 || !got[0].ObjectID.IsEqual(valid) {
		t.Fatalf("delivered %v, want only the result for %v", got, valid)
	}
}

func TestSearchSurvivesAFailingSearcher(t *testing.T) {
	f := newExtStreamFixture(t, nil)
	if err := f.mod.AddSearcher(&fanoutSearcher{err: errFanoutProvider}); err != nil {
		t.Fatalf("AddSearcher: %v", err)
	}

	out, err := f.mod.Search(astral.NewContext(nil), &objectsapi.Search{})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}

	if got := extStreamCollect(t, out); len(got) != 0 {
		t.Fatalf("delivered %d results, want none", len(got))
	}
}

func TestSearchSkipsAnExpiredExternalSearcher(t *testing.T) {
	f := newExtStreamFixture(t, func(s channel.Sender) {
		_ = s.Send(&objectsapi.SearchResult{ObjectID: &astral.ObjectID{Size: 1}})
		_ = s.Send(&astral.EOS{})
	})
	if err := f.mod.AddSearcher(f.searcher(fanoutExpiredLease())); err != nil {
		t.Fatalf("AddSearcher: %v", err)
	}

	out, err := f.mod.Search(astral.NewContext(nil), &objectsapi.Search{})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}

	if got := extStreamCollect(t, out); len(got) != 0 {
		t.Fatalf("delivered %d results, want none", len(got))
	}
	if n := len(f.router.routed()); n != 0 {
		t.Fatalf("expired searcher's peer was queried %d times, want 0", n)
	}
}

func TestSearchAsksALiveExternalSearcher(t *testing.T) {
	want := &astral.ObjectID{Size: 1}
	f := newExtStreamFixture(t, func(s channel.Sender) {
		_ = s.Send(&objectsapi.SearchResult{ObjectID: want})
		_ = s.Send(&astral.EOS{})
	})
	if err := f.mod.AddSearcher(f.searcher(newExternalLease(time.Now(), time.Hour))); err != nil {
		t.Fatalf("AddSearcher: %v", err)
	}

	out, err := f.mod.Search(astral.NewContext(nil), &objectsapi.Search{})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}

	got := extStreamCollect(t, out)
	if len(got) != 1 || !got[0].SourceID.IsEqual(f.provider) || !got[0].ObjectID.IsEqual(want) {
		t.Fatalf("delivered %v, want one result for %v from the live peer %v", got, want, f.provider)
	}
}

func TestSearchDoesNotAskTheNodeItself(t *testing.T) {
	f := newExtStreamFixture(t, nil)

	out, err := f.mod.Search(fanoutNetworkCtx(), &objectsapi.Search{
		Sources:     []*astral.Identity{f.mod.node.Identity()},
		SourcesOnly: true,
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}

	if got := extStreamCollect(t, out); len(got) != 0 {
		t.Fatalf("delivered %d results, want none", len(got))
	}
	if n := len(f.router.routed()); n != 0 {
		t.Fatalf("node routed %d queries to itself, want 0", n)
	}
}

func TestSearchAsksNoSourceOutsideTheNetworkZone(t *testing.T) {
	f := newExtStreamFixture(t, nil)

	out, err := f.mod.Search(astral.NewContext(nil).WithZone(astral.ZoneDevice|astral.ZoneVirtual), &objectsapi.Search{
		Sources:     []*astral.Identity{f.provider},
		SourcesOnly: true,
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}

	if got := extStreamCollect(t, out); len(got) != 0 {
		t.Fatalf("delivered %d results, want none", len(got))
	}
	if n := len(f.router.routed()); n != 0 {
		t.Fatalf("source was queried %d times without the network zone, want 0", n)
	}
}

func TestSearchDeliversWhatARemoteSourceSends(t *testing.T) {
	want := &astral.ObjectID{Size: 5}
	f := newExtStreamFixture(t, func(s channel.Sender) {
		_ = s.Send(&objectsapi.SearchResult{ObjectID: want})
		_ = s.Send(&astral.EOS{})
	})

	out, err := f.mod.Search(fanoutNetworkCtx(), &objectsapi.Search{
		Query:       objectsapi.SearchQuery{Query: "x"},
		Sources:     []*astral.Identity{f.provider},
		SourcesOnly: true,
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}

	got := extStreamCollect(t, out)
	if len(got) != 1 || !got[0].ObjectID.IsEqual(want) {
		t.Fatalf("delivered %v, want the remote result for %v", got, want)
	}

	queries := f.router.routed()
	if len(queries) != 1 {
		t.Fatalf("routed %d queries, want 1", len(queries))
	}
	if !queries[0].Target.IsEqual(f.provider) {
		t.Fatalf("query target %v, want the source %v", queries[0].Target, f.provider)
	}
	if !queries[0].Caller.IsEqual(f.mod.node.Identity()) {
		t.Fatalf("query caller %v, want the node %v", queries[0].Caller, f.mod.node.Identity())
	}
}

func TestSearchDropsInvalidResultsFromARemoteSource(t *testing.T) {
	want := &astral.ObjectID{Size: 5}
	f := newExtStreamFixture(t, func(s channel.Sender) {
		_ = s.Send(&objectsapi.SearchResult{ObjectID: &astral.ObjectID{}})
		_ = s.Send(&objectsapi.SearchResult{ObjectID: want})
		_ = s.Send(&astral.EOS{})
	})

	out, err := f.mod.Search(fanoutNetworkCtx(), &objectsapi.Search{
		Sources:     []*astral.Identity{f.provider},
		SourcesOnly: true,
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}

	got := extStreamCollect(t, out)
	if len(got) != 1 || !got[0].ObjectID.IsEqual(want) {
		t.Fatalf("delivered %v, want only the result for %v", got, want)
	}
}

func TestSearchClosesWhenARemoteSourceRefuses(t *testing.T) {
	f := newExtStreamFixture(t, nil)

	out, err := f.mod.Search(fanoutNetworkCtx(), &objectsapi.Search{
		Sources:     []*astral.Identity{f.provider},
		SourcesOnly: true,
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}

	if got := extStreamCollect(t, out); len(got) != 0 {
		t.Fatalf("delivered %d results, want none", len(got))
	}
	if n := len(f.router.routed()); n != 1 {
		t.Fatalf("source was queried %d times, want 1", n)
	}
}

func TestFindDropsInvalidProviders(t *testing.T) {
	f := newExtStreamFixture(t, nil)
	valid := astral.GenerateIdentity()
	if err := f.mod.AddFinder(&fanoutFinder{items: []*astral.Identity{nil, {}, valid}}); err != nil {
		t.Fatalf("AddFinder: %v", err)
	}

	out, err := f.mod.Find(astral.NewContext(nil), &astral.ObjectID{Size: 1})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}

	got := extStreamCollect(t, out)
	if len(got) != 1 || !got[0].IsEqual(valid) {
		t.Fatalf("delivered %v, want only %v", got, valid)
	}
}

func TestFindSurvivesAFailingFinder(t *testing.T) {
	f := newExtStreamFixture(t, nil)
	other := astral.GenerateIdentity()
	if err := f.mod.AddFinder(&fanoutFinder{err: errFanoutProvider}); err != nil {
		t.Fatalf("AddFinder: %v", err)
	}
	if err := f.mod.AddFinder(&fanoutFinder{items: []*astral.Identity{other}}); err != nil {
		t.Fatalf("AddFinder: %v", err)
	}

	out, err := f.mod.Find(astral.NewContext(nil), &astral.ObjectID{Size: 1})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}

	got := extStreamCollect(t, out)
	if len(got) != 1 || !got[0].IsEqual(other) {
		t.Fatalf("delivered %v, want the healthy finder's %v", got, other)
	}
}

func TestFindSkipsAnExpiredExternalFinder(t *testing.T) {
	f := newExtStreamFixture(t, func(s channel.Sender) {
		_ = s.Send(astral.GenerateIdentity())
		_ = s.Send(&astral.EOS{})
	})
	if err := f.mod.AddFinder(f.finder(fanoutExpiredLease())); err != nil {
		t.Fatalf("AddFinder: %v", err)
	}

	out, err := f.mod.Find(astral.NewContext(nil), &astral.ObjectID{Size: 1})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}

	if got := extStreamCollect(t, out); len(got) != 0 {
		t.Fatalf("delivered %d providers, want none", len(got))
	}
	if n := len(f.router.routed()); n != 0 {
		t.Fatalf("expired finder's peer was queried %d times, want 0", n)
	}
}

// fanoutRemoval is one external provider kind as far as unregistering goes.
type fanoutRemoval struct {
	name string
	// build returns a live external provider for peer as the add and remove
	// calls the module offers for it. Building registers nothing.
	build func(f *extStreamFixture, peer *astral.Identity) (add func() error, remove func())
	count func(m *Module) int
}

func fanoutRemovals() []fanoutRemoval {
	live := func() *externalLease { return newExternalLease(time.Now(), time.Hour) }

	return []fanoutRemoval{
		{
			name: "describer",
			build: func(f *extStreamFixture, peer *astral.Identity) (func() error, func()) {
				d := NewExternalDescriber(f.mod, peer, live())
				return func() error { return f.mod.AddDescriber(d) }, func() { f.mod.removeExternalDescriber(d) }
			},
			count: func(m *Module) int { return m.describers.Count() },
		},
		{
			name: "finder",
			build: func(f *extStreamFixture, peer *astral.Identity) (func() error, func()) {
				p := NewExternalFinder(f.mod, peer, live())
				return func() error { return f.mod.AddFinder(p) }, func() { f.mod.removeExternalFinder(p) }
			},
			count: func(m *Module) int { return m.finders.Count() },
		},
		{
			name: "searcher",
			build: func(f *extStreamFixture, peer *astral.Identity) (func() error, func()) {
				s := NewExternalSearcher(f.mod, peer, live())
				return func() error { return f.mod.AddSearcher(s) }, func() { f.mod.removeExternalSearcher(s) }
			},
			count: func(m *Module) int { return m.searchers.Count() },
		},
	}
}

// TestRemoveExternalProviderTouchesOnlyTheNamedOne: removing a registered
// external provider drops exactly that one, and removing it again, or one that
// was never registered, changes nothing.
func TestRemoveExternalProviderTouchesOnlyTheNamedOne(t *testing.T) {
	for _, r := range fanoutRemovals() {
		t.Run(r.name, func(t *testing.T) {
			f := newExtStreamFixture(t, nil)

			addKept, removeKept := r.build(f, astral.GenerateIdentity())
			_, removeStray := r.build(f, astral.GenerateIdentity())
			if err := addKept(); err != nil {
				t.Fatalf("register: %v", err)
			}

			removeStray()
			if got := r.count(f.mod); got != 1 {
				t.Fatalf("count after removing a provider never registered: got %d, want 1", got)
			}

			removeKept()
			if got := r.count(f.mod); got != 0 {
				t.Fatalf("count after removing the registered provider: got %d, want 0", got)
			}

			removeKept()
			if got := r.count(f.mod); got != 0 {
				t.Fatalf("count after removing it again: got %d, want 0", got)
			}
		})
	}
}
