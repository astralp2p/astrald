package objects

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/sig"
)

// note: externalRegistrationProvider is an internal provider: it names a source identity and holds no lease, so it has no renew method.
type externalRegistrationProvider struct {
	id *astral.Identity
}

func (p *externalRegistrationProvider) SourceIdentity() *astral.Identity { return p.id }

func (p *externalRegistrationProvider) DescribeObject(*astral.Context, *astral.ObjectID) (<-chan *objects.Descriptor, error) {
	return nil, nil
}

func (p *externalRegistrationProvider) SearchObject(*astral.Context, objects.SearchQuery) (<-chan *objects.SearchResult, error) {
	return nil, nil
}

func (p *externalRegistrationProvider) FindObject(*astral.Context, *astral.ObjectID) (<-chan *astral.Identity, error) {
	return nil, nil
}

// note: externalRegistrationModule returns a Module with the default config, a logger and a node that names its identity, which is all registration and the sweep use.
func externalRegistrationModule() *Module {
	self := astral.GenerateIdentity()
	return &Module{config: defaultConfig, log: log.New(self), node: testNode{id: self}}
}

// note: expectExternalRegistrationExpiry checks that lease expires within [before+d, after+d], the window time.Now can fall in during the call.
func expectExternalRegistrationExpiry(t *testing.T, lease *objects.RegistrationLease, before, after time.Time, d time.Duration) {
	t.Helper()

	got := lease.ExpiresAt.Time()
	if got.Before(before.Add(d)) || got.After(after.Add(d)) {
		t.Fatalf("ExpiresAt: got %v, want within [%v, %v]", got, before.Add(d), after.Add(d))
	}
}

func TestRenewExternal_InternalProviderIsNotRenewed(t *testing.T) {
	id := astral.GenerateIdentity()

	var set sig.Set[objects.Describer]
	if err := set.Add(&externalRegistrationProvider{id: id}); err != nil {
		t.Fatalf("add: %v", err)
	}

	expiresAt, ok := renewExternal(&set, id, time.Now(), time.Hour)
	if ok {
		t.Fatal("an internal provider was renewed")
	}
	if !expiresAt.IsZero() {
		t.Fatalf("expiry: got %v, want the zero time", expiresAt)
	}
}

func TestRenewExternal_ExternalDescriberIsRenewed(t *testing.T) {
	mod := externalRegistrationModule()
	id := astral.GenerateIdentity()
	start := time.Now()
	external := NewExternalDescriber(mod, id, newExternalLease(start, time.Minute))

	var set sig.Set[objects.Describer]
	// note: the provider without a source identity is skipped before the external one is reached.
	if err := set.Add(&recordingDescriber{}, external); err != nil {
		t.Fatalf("add: %v", err)
	}

	now := start.Add(30 * time.Second)
	expiresAt, ok := renewExternal(&set, id, now, time.Hour)
	if !ok {
		t.Fatal("the external describer was not renewed")
	}
	if want := now.Add(time.Hour); !expiresAt.Equal(want) {
		t.Fatalf("expiry: got %v, want %v", expiresAt, want)
	}
	if got, want := external.lease.expiry(), now.Add(time.Hour); !got.Equal(want) {
		t.Fatalf("lease expiry: got %v, want %v", got, want)
	}

	if _, ok := renewExternal(&set, astral.GenerateIdentity(), now, time.Hour); ok {
		t.Fatal("a different identity renewed the external describer")
	}
}

func TestNewRegistrationLease_CarriesDurationAndExpiry(t *testing.T) {
	expiresAt := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	lease := newRegistrationLease(2*time.Hour, expiresAt)

	if got, want := lease.Duration.Duration(), 2*time.Hour; got != want {
		t.Fatalf("Duration: got %v, want %v", got, want)
	}
	if got := lease.ExpiresAt.Time(); !got.Equal(expiresAt) {
		t.Fatalf("ExpiresAt: got %v, want %v", got, expiresAt)
	}
}

func TestRegisterExternalDescriber_RenewsInPlace(t *testing.T) {
	mod := externalRegistrationModule()
	id := astral.GenerateIdentity()

	before := time.Now()
	first, err := mod.registerExternalDescriber(id, 0)
	after := time.Now()
	if err != nil {
		t.Fatalf("first registration: %v", err)
	}
	if got, want := first.Duration.Duration(), time.Hour; got != want {
		t.Fatalf("Duration: got %v, want the default %v", got, want)
	}
	expectExternalRegistrationExpiry(t, first, before, after, time.Hour)
	if got := mod.describers.Count(); got != 1 {
		t.Fatalf("describers after the first registration: got %v, want 1", got)
	}

	before = time.Now()
	second, err := mod.registerExternalDescriber(id, 0)
	after = time.Now()
	if err != nil {
		t.Fatalf("second registration: %v", err)
	}
	if got := mod.describers.Count(); got != 1 {
		t.Fatalf("describers after the renewal: got %v, want 1", got)
	}
	if got, want := second.Duration.Duration(), time.Hour; got != want {
		t.Fatalf("renewal Duration: got %v, want the default %v", got, want)
	}
	expectExternalRegistrationExpiry(t, second, before, after, time.Hour)
}

func TestRegisterExternalDescriber_KeepsAnInternalProviderOfTheSameIdentity(t *testing.T) {
	mod := externalRegistrationModule()
	id := astral.GenerateIdentity()
	internal := &externalRegistrationProvider{id: id}
	if err := mod.describers.Add(internal); err != nil {
		t.Fatalf("add: %v", err)
	}

	if _, err := mod.registerExternalDescriber(id, 0); err != nil {
		t.Fatalf("register: %v", err)
	}

	if got := mod.describers.Count(); got != 2 {
		t.Fatalf("describers: got %v, want the internal provider and the external registration", got)
	}
	if !mod.describers.Contains(internal) {
		t.Fatal("registration replaced the internal provider")
	}
}

func TestRegisterExternalSearcher_ClampsToTheMaximum(t *testing.T) {
	mod := externalRegistrationModule()

	before := time.Now()
	lease, err := mod.registerExternalSearcher(astral.GenerateIdentity(), 999*time.Hour)
	after := time.Now()
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	if got, want := lease.Duration.Duration(), 6*time.Hour; got != want {
		t.Fatalf("Duration: got %v, want the maximum %v", got, want)
	}
	expectExternalRegistrationExpiry(t, lease, before, after, 6*time.Hour)
	if got := mod.searchers.Count(); got != 1 {
		t.Fatalf("searchers: got %v, want 1", got)
	}
}

func TestRegisterExternalSearcher_RenewsInPlace(t *testing.T) {
	mod := externalRegistrationModule()
	id := astral.GenerateIdentity()

	if _, err := mod.registerExternalSearcher(id, time.Hour); err != nil {
		t.Fatalf("first registration: %v", err)
	}

	before := time.Now()
	second, err := mod.registerExternalSearcher(id, time.Hour)
	after := time.Now()
	if err != nil {
		t.Fatalf("second registration: %v", err)
	}

	if got := mod.searchers.Count(); got != 1 {
		t.Fatalf("searchers: got %v, want 1", got)
	}
	if got, want := second.Duration.Duration(), time.Hour; got != want {
		t.Fatalf("renewal Duration: got %v, want %v", got, want)
	}
	expectExternalRegistrationExpiry(t, second, before, after, time.Hour)
}

func TestRegisterExternalFinder_RenewsInPlace(t *testing.T) {
	mod := externalRegistrationModule()
	id := astral.GenerateIdentity()

	before := time.Now()
	first, err := mod.registerExternalFinder(id, 30*time.Minute)
	after := time.Now()
	if err != nil {
		t.Fatalf("first registration: %v", err)
	}
	if got, want := first.Duration.Duration(), 30*time.Minute; got != want {
		t.Fatalf("Duration: got %v, want %v", got, want)
	}
	expectExternalRegistrationExpiry(t, first, before, after, 30*time.Minute)

	before = time.Now()
	second, err := mod.registerExternalFinder(id, 30*time.Minute)
	after = time.Now()
	if err != nil {
		t.Fatalf("second registration: %v", err)
	}

	if got := mod.finders.Count(); got != 1 {
		t.Fatalf("finders: got %v, want 1", got)
	}
	if got, want := second.Duration.Duration(), 30*time.Minute; got != want {
		t.Fatalf("renewal Duration: got %v, want %v", got, want)
	}
	expectExternalRegistrationExpiry(t, second, before, after, 30*time.Minute)
}

func TestRemoveExpiredRegistrations_RemovesOnlyExpiredExternals(t *testing.T) {
	mod := externalRegistrationModule()
	now := time.Now()
	expired := func() *externalLease { return newExternalLease(now.Add(-2*time.Minute), time.Minute) }
	live := func() *externalLease { return newExternalLease(now, time.Hour) }

	expiredDescriber := NewExternalDescriber(mod, astral.GenerateIdentity(), expired())
	liveDescriber := NewExternalDescriber(mod, astral.GenerateIdentity(), live())
	internalDescriber := &externalRegistrationProvider{id: astral.GenerateIdentity()}
	if err := mod.describers.Add(expiredDescriber, liveDescriber, internalDescriber); err != nil {
		t.Fatalf("add describers: %v", err)
	}

	expiredSearcher := NewExternalSearcher(mod, astral.GenerateIdentity(), expired())
	liveSearcher := NewExternalSearcher(mod, astral.GenerateIdentity(), live())
	internalSearcher := &externalRegistrationProvider{id: astral.GenerateIdentity()}
	if err := mod.searchers.Add(expiredSearcher, liveSearcher, internalSearcher); err != nil {
		t.Fatalf("add searchers: %v", err)
	}

	expiredFinder := NewExternalFinder(mod, astral.GenerateIdentity(), expired())
	liveFinder := NewExternalFinder(mod, astral.GenerateIdentity(), live())
	internalFinder := &externalRegistrationProvider{id: astral.GenerateIdentity()}
	if err := mod.finders.Add(expiredFinder, liveFinder, internalFinder); err != nil {
		t.Fatalf("add finders: %v", err)
	}

	mod.removeExpiredRegistrations(now)

	if mod.describers.Contains(expiredDescriber) {
		t.Error("the expired describer is still registered")
	}
	if !mod.describers.Contains(liveDescriber) || !mod.describers.Contains(internalDescriber) {
		t.Error("a live or internal describer was removed")
	}
	if mod.searchers.Contains(expiredSearcher) {
		t.Error("the expired searcher is still registered")
	}
	if !mod.searchers.Contains(liveSearcher) || !mod.searchers.Contains(internalSearcher) {
		t.Error("a live or internal searcher was removed")
	}
	if mod.finders.Contains(expiredFinder) {
		t.Error("the expired finder is still registered")
	}
	if !mod.finders.Contains(liveFinder) || !mod.finders.Contains(internalFinder) {
		t.Error("a live or internal finder was removed")
	}
}

func TestSweepExternalRegistrations_ReturnsOnCancelledContext(t *testing.T) {
	// note: an unset sweep interval takes the one-minute default, so the ticker cannot fire before the cancelled context is seen.
	mod := externalRegistrationModule()
	expired := NewExternalDescriber(mod, astral.GenerateIdentity(), newExternalLease(time.Now().Add(-time.Hour), time.Minute))
	if err := mod.describers.Add(expired); err != nil {
		t.Fatalf("add: %v", err)
	}

	ctx, cancel := astral.NewContext(nil).WithCancel()
	cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		mod.sweepExternalRegistrations(ctx)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the sweep did not return after its context was cancelled")
	}

	if !mod.describers.Contains(expired) {
		t.Fatal("the sweep removed a registration after its context was cancelled")
	}
}
