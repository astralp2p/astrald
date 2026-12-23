package objects

import (
	"errors"
	"sync"
	"testing"

	"github.com/astralp2p/astral-go/astral"
)

// opLookupZoneFinder answers FindObject with no providers and keeps the zone of every context it was asked with.
type opLookupZoneFinder struct {
	mu    sync.Mutex
	zones []astral.Zone
}

func (f *opLookupZoneFinder) FindObject(ctx *astral.Context, _ *astral.ObjectID) (<-chan *astral.Identity, error) {
	f.mu.Lock()
	f.zones = append(f.zones, ctx.Zone())
	f.mu.Unlock()

	out := make(chan *astral.Identity)
	close(out)
	return out, nil
}

func (f *opLookupZoneFinder) asked() []astral.Zone {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]astral.Zone(nil), f.zones...)
}

// opLookupRejected fails unless err is a rejection of the query and w received no bytes.
func opLookupRejected(t *testing.T, err error, w *recordingWriter) {
	t.Helper()

	var rejected *astral.ErrRejected
	if !errors.As(err, &rejected) {
		t.Fatalf("route returned %v; want a rejection", err)
	}
	if n := w.written(); n != 0 {
		t.Fatalf("the op wrote %d bytes before rejecting; want none", n)
	}
}

func TestOpRead_RejectsWhatItCannotRead(t *testing.T) {
	f := newOpFixture(t)
	stored := f.store(t, []byte("stored"))
	unknown := &astral.ObjectID{Size: 7, Hash: [32]byte{9}}

	cases := []struct {
		name  string
		query string
	}{
		{"missing repo", "objects.read?repo=missing&id=" + stored.String()},
		{"unknown id in repo", "objects.read?repo=main&id=" + unknown.String()},
		{"unknown id without repo", "objects.read?id=" + unknown.String()},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newRecordingWriter()

			err := route(t, f.mod.OpRead, astral.GenerateIdentity(), tc.query, w)

			opLookupRejected(t, err, w)
		})
	}
}

func TestOpFind_DeduplicatesProvidersAcrossFinders(t *testing.T) {
	f := newOpFixture(t)
	provider := astral.GenerateIdentity()
	for range 2 {
		if err := f.mod.AddFinder(&recordingFinder{provider: provider}); err != nil {
			t.Fatalf("add finder: %v", err)
		}
	}
	id := &astral.ObjectID{Size: 4, Hash: [32]byte{4}}

	got := streamed[*astral.Identity](t, call(t, f.mod.OpFind, "objects.find?id="+id.String()))
	if !got.IsEqual(provider) {
		t.Fatalf("answered %v; want %v", got, provider)
	}
}

func TestOpFind_ZeroIDAnswersError(t *testing.T) {
	f := newOpFixture(t)
	finder := &recordingFinder{provider: astral.GenerateIdentity()}
	if err := f.mod.AddFinder(finder); err != nil {
		t.Fatalf("add finder: %v", err)
	}

	got := opLookupErrorText(t, call(t, f.mod.OpFind, "objects.find?id="+(&astral.ObjectID{}).String()))
	if got != "id is required" {
		t.Fatalf("answered %q; want %q", got, "id is required")
	}
	if asked := finder.recorded(); len(asked) != 0 {
		t.Fatalf("finder was asked about %v for a zero ID; want no call", asked)
	}
}

func TestOpFind_NetworkOriginExcludesNetworkZone(t *testing.T) {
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
			finder := &opLookupZoneFinder{}
			if err := f.mod.AddFinder(finder); err != nil {
				t.Fatalf("add finder: %v", err)
			}
			id := &astral.ObjectID{Size: 4, Hash: [32]byte{4}}

			w := &bufferWriter{closed: make(chan struct{})}
			if err := routeFrom(t, f.mod.OpFind, astral.GenerateIdentity(), tc.origin, "objects.find?id="+id.String(), w); err != nil {
				t.Fatalf("route: %v", err)
			}
			replies := decodeReplies(t, awaitReply(t, w))
			if len(replies) != 1 {
				t.Fatalf("answered %v; want only an EOS", replies)
			}

			zones := finder.asked()
			if len(zones) != 1 {
				t.Fatalf("finder was asked %d times; want 1", len(zones))
			}
			if got := zones[0].Is(astral.ZoneNetwork); got != tc.wantNetwork {
				t.Fatalf("finder context zone %v has network = %v; want %v", zones[0], got, tc.wantNetwork)
			}
		})
	}
}
