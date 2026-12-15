package swarmstate

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// scanView hides the index of a *Store, so the reads over it scan.
type scanView struct{ View }

// contractIDs returns the IDs of contracts, in order.
func contractIDs(t testing.TB, contracts []*auth.SignedContract) []astral.ObjectID {
	t.Helper()
	ids := []astral.ObjectID{}
	for _, sc := range contracts {
		id, err := astral.ResolveObjectID(sc)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, *id)
	}
	return ids
}

// eachMembership returns what EachMembership passes fn, in order.
func eachMembership(set View, swarmUser *astral.Identity) (found []*auth.SignedContract) {
	EachMembership(set, swarmUser, func(sc *auth.SignedContract) bool {
		found = append(found, sc)
		return true
	})
	return found
}

// assertIndexEqualsScan checks that Memberships, EachMembership and
// ContractsTo answer the same from the index of s as from a scan of s, for
// every issuer in users and every subject in ids.
func assertIndexEqualsScan(t *testing.T, s *Store, users, ids []*astral.Identity) {
	t.Helper()
	scan := scanView{s}
	same := func(what string, index, scanned []*auth.SignedContract) {
		t.Helper()
		if got, want := contractIDs(t, index), contractIDs(t, scanned); !slices.Equal(got, want) {
			t.Errorf("%s: index %v, scan %v", what, got, want)
		}
	}
	for i, u := range users {
		same(fmt.Sprintf("EachMembership of user %v", i), eachMembership(s, u), eachMembership(scan, u))
		for j, id := range ids {
			same(fmt.Sprintf("Memberships of user %v to %v", i, j), Memberships(s, u, id), Memberships(scan, u, id))
		}
	}
	for j, id := range ids {
		same(fmt.Sprintf("ContractsTo %v", j), ContractsTo(s, id), ContractsTo(scan, id))
	}
}

// TestMembershipsIndexEqualsAScan: the index answers as a scan of the set,
// after Add, after a Load that admits in several passes, and after a Rescan.
func TestMembershipsIndexEqualsAScan(t *testing.T) {
	u, m1, m2, x, app := newKey(), newKey(), newKey(), newKey(), newKey()
	until := time.Now().Add(30 * time.Minute)
	users := []*astral.Identity{u.id, x.id}
	ids := []*astral.Identity{u.id, m1.id, m2.id, x.id, app.id, newKey().id}
	admit := AdmitAnchored(testKinds(), u.id, verifySig)

	first := []astral.Object{
		membership(t, u, m1),
		management(t, u, m1, manageSwarmAction, until),
		contract(t, m1, app, otherAction, until),
		membership(t, u, m2),
		contract(t, u, m1, memberAction, time.Now().Add(2*time.Hour)),
		contract(t, u, x, otherAction, until),
		expulsion(t, u, m2.id),
	}
	files := newMemFiles()
	added := New(files, testKinds(), verifyEntry, admit)
	for _, obj := range first {
		if _, err := added.Add(astral.NewContext(nil), obj); err != nil {
			t.Fatal(err)
		}
	}
	assertIndexEqualsScan(t, added, users, ids)

	// why the reverse listing: each contract is listed before the Membership
	// it rests on, so Load admits it in a later pass.
	var names []string
	for i := len(first) - 1; i >= 0; i-- {
		names = append(names, Name(*mustID(t, first[i]), first[i]))
	}
	loaded := New(&orderedFiles{memFiles: files, names: names}, testKinds(), verifyEntry, admit)
	if err := loaded.Load(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}
	if loaded.Head() != uint64(len(first)) {
		t.Fatalf("Load indexed %v entries, want %v", loaded.Head(), len(first))
	}
	assertIndexEqualsScan(t, loaded, users, ids)

	rescanned := New(files, testKinds(), verifyEntry, admit)
	if err := rescanned.Load(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}
	m3 := newKey()
	putEntry(t, files, management(t, u, m3, manageUserDataAction, until))
	putEntry(t, files, membership(t, u, m3))
	putEntry(t, files, contract(t, m3, app, otherAction, until))
	if err := rescanned.Rescan(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}
	if rescanned.Head() != uint64(len(first))+3 {
		t.Fatalf("Rescan indexed %v entries, want %v", rescanned.Head(), len(first)+3)
	}
	assertIndexEqualsScan(t, rescanned, users, append(ids, m3.id))
}

// TestMembershipsLeaveOutOtherIssuersAndExtraPermits: Memberships and
// EachMembership list only the Memberships the user issued, from the index
// and from a scan, and no contract of another issuer, with an extra permit,
// or with another permit.
func TestMembershipsLeaveOutOtherIssuersAndExtraPermits(t *testing.T) {
	u, m, x := newKey(), newKey(), newKey()
	until := time.Now().Add(30 * time.Minute)
	want := membership(t, u, m)
	// note: setOf admits any entry; AdmitAnchored rejects all but want and
	// the management contract.
	set := setOf(t,
		membership(t, x, m),
		want,
		withPermits(t, u, m, until, memberAction, otherAction),
		management(t, u, m, manageSwarmAction, until),
		contract(t, u, m, otherAction, until),
	)

	for name, view := range map[string]View{"index": set, "scan": scanView{set}} {
		if got := contractIDs(t, Memberships(view, u.id, m.id)); !slices.Equal(got, contractIDs(t, []*auth.SignedContract{want})) {
			t.Errorf("%s: Memberships = %v, want only %v", name, got, mustID(t, want))
		}
		if got := contractIDs(t, eachMembership(view, u.id)); !slices.Equal(got, contractIDs(t, []*auth.SignedContract{want})) {
			t.Errorf("%s: EachMembership = %v, want only %v", name, got, mustID(t, want))
		}
		if got := ContractsTo(view, m.id); len(got) != 5 {
			t.Errorf("%s: ContractsTo has %v contracts, want all 5", name, len(got))
		}
	}
}

// TestContractsToEqualsAScan: ContractsTo lists every signed contract to the
// subject, in insertion order, whoever issued it and whatever it permits,
// and an append to the list does not reach the index.
func TestContractsToEqualsAScan(t *testing.T) {
	u, m, x := newKey(), newKey(), newKey()
	until := time.Now().Add(30 * time.Minute)
	toM := []astral.Object{
		membership(t, u, m),
		contract(t, x, m, otherAction, until),
		management(t, u, m, manageUserDataAction, until),
	}
	set := setOf(t, toM[0], membership(t, u, x), toM[1], expulsion(t, u, m.id), toM[2])

	var want []astral.ObjectID
	for _, obj := range toM {
		want = append(want, *mustID(t, obj))
	}
	got := ContractsTo(set, m.id)
	if ids := contractIDs(t, got); !slices.Equal(ids, want) {
		t.Errorf("index: ContractsTo = %v, want %v", ids, want)
	}
	if ids := contractIDs(t, ContractsTo(scanView{set}, m.id)); !slices.Equal(ids, want) {
		t.Errorf("scan: ContractsTo = %v, want %v", ids, want)
	}

	_ = append(got, contract(t, u, x, otherAction, until))
	later := contract(t, u, m, otherAction, until)
	if _, err := set.Add(astral.NewContext(nil), later); err != nil {
		t.Fatal(err)
	}
	if ids := contractIDs(t, ContractsTo(set, m.id)); !slices.Equal(ids, append(want, *mustID(t, later))) {
		t.Errorf("after an append and an Add: ContractsTo = %v, want %v and %v", ids, want, mustID(t, later))
	}
	if got := ContractsTo(set, newKey().id); len(got) != 0 {
		t.Errorf("ContractsTo an unknown identity = %v, want none", got)
	}
}

// TestIsMemberIsAnyMembershipOfTheUser: IsMember answers whether the set
// holds any Membership the user issued to the identity, expired or renewed,
// from the index as from a scan.
func TestIsMemberIsAnyMembershipOfTheUser(t *testing.T) {
	u, m, renewed, expired, foreign, extra, managed := newKey(), newKey(), newKey(), newKey(), newKey(), newKey(), newKey()
	until := time.Now().Add(30 * time.Minute)
	set := setOf(t,
		membership(t, u, m),
		membership(t, u, renewed),
		contract(t, u, renewed, memberAction, time.Now().Add(2*time.Hour)),
		contract(t, u, expired, memberAction, time.Now().Add(-time.Hour)),
		membership(t, m, foreign),
		withPermits(t, u, extra, until, memberAction, otherAction),
		management(t, u, managed, manageSwarmAction, until),
	)

	tests := []struct {
		name   string
		id     *astral.Identity
		member bool
	}{
		{"member", m.id, true},
		{"renewed member", renewed.id, true},
		{"expired member", expired.id, true},
		{"member of another issuer", foreign.id, false},
		{"subject of a membership with an extra permit", extra.id, false},
		{"subject of a management contract alone", managed.id, false},
		{"the user", u.id, false},
		{"unknown identity", newKey().id, false},
	}
	for _, tt := range tests {
		for name, view := range map[string]View{"index": set, "scan": scanView{set}} {
			if got := IsMember(view, u.id, tt.id); got != tt.member {
				t.Errorf("%s, %s: IsMember = %v, want %v", tt.name, name, got, tt.member)
			}
		}
	}
}

// hookLog records the order in which the hooks of a store run, and what
// Applying reports inside each.
type hookLog struct {
	mu    sync.Mutex
	s     *Store
	calls []string
}

func (l *hookLog) record(hook string, id *astral.ObjectID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, fmt.Sprintf("%s %v applying=%v", hook, id, l.s.Applying(id)))
}

// logHooks registers two OnAdded hooks and one OnApplied hook on s that
// record into the returned log.
func logHooks(s *Store) *hookLog {
	l := &hookLog{s: s}
	s.OnAdded(func(id *astral.ObjectID, _ astral.Object) { l.record("added1", id) })
	s.OnAdded(func(id *astral.ObjectID, _ astral.Object) { l.record("added2", id) })
	s.OnApplied(func(id *astral.ObjectID) { l.record("applied", id) })
	return l
}

// wantHooks is the log of the hooks of the entries ids run one entry after
// another: both OnAdded hooks with Applying true, then OnApplied with
// Applying false.
func wantHooks(ids ...*astral.ObjectID) []string {
	var want []string
	for _, id := range ids {
		want = append(want,
			fmt.Sprintf("added1 %v applying=true", id),
			fmt.Sprintf("added2 %v applying=true", id),
			fmt.Sprintf("applied %v applying=false", id),
		)
	}
	return want
}

// TestOnAppliedRunsAfterEveryOnAddedHook: Add and Rescan run OnApplied once
// per entry, after every OnAdded hook of the entry.
func TestOnAppliedRunsAfterEveryOnAddedHook(t *testing.T) {
	files := newMemFiles()
	s := New(files, testKinds(), verifyContract, acceptAll)
	if err := s.Load(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}
	l := logHooks(s)

	viaAdd := signedContract(t, newKey(), newKey(), 1)
	id, err := s.Add(astral.NewContext(nil), viaAdd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(astral.NewContext(nil), viaAdd); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(l.calls, wantHooks(id)) {
		t.Errorf("Add: hooks ran %q, want %q", l.calls, wantHooks(id))
	}

	l.calls = nil
	viaRescan := []*astral.ObjectID{
		putEntry(t, files, signedContract(t, newKey(), newKey(), 1)),
		putEntry(t, files, signedContract(t, newKey(), newKey(), 1)),
	}
	if err := s.Rescan(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}
	order := idsOf(s)[1:]
	if !slices.Equal(l.calls, wantHooks(order...)) {
		t.Errorf("Rescan: hooks ran %q, want %q", l.calls, wantHooks(order...))
	}
	if len(order) != len(viaRescan) {
		t.Errorf("Rescan indexed %v, want %v", order, viaRescan)
	}
}

// TestApplyingIsTrueOnlyInsideTheHooks: Applying is true for an entry while
// its OnAdded hooks run, and false inside its OnApplied hooks, after Add or
// Rescan returns, after Load, and for an entry the set lacks.
func TestApplyingIsTrueOnlyInsideTheHooks(t *testing.T) {
	files := newMemFiles()
	loadedID := putEntry(t, files, signedContract(t, newKey(), newKey(), 1))
	s := New(files, testKinds(), verifyContract, acceptAll)
	l := logHooks(s)
	if err := s.Load(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}
	if s.Applying(loadedID) || len(l.calls) != 0 {
		t.Errorf("after Load: Applying %v, hooks %q; want false, none", s.Applying(loadedID), l.calls)
	}

	missing := mustID(t, signedContract(t, newKey(), newKey(), 1))
	if s.Applying(missing) || s.Applying(nil) {
		t.Errorf("Applying of an entry the set lacks %v, of nil %v; want false", s.Applying(missing), s.Applying(nil))
	}

	added, err := s.Add(astral.NewContext(nil), signedContract(t, newKey(), newKey(), 1))
	if err != nil {
		t.Fatal(err)
	}
	rescanned := putEntry(t, files, signedContract(t, newKey(), newKey(), 1))
	if err := s.Rescan(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}

	if want := wantHooks(added, rescanned); !slices.Equal(l.calls, want) {
		t.Errorf("hooks ran %q, want %q", l.calls, want)
	}
	for _, id := range []*astral.ObjectID{loadedID, added, rescanned} {
		if s.Applying(id) {
			t.Errorf("Applying(%v) after its hooks, want false", id)
		}
	}
}

// TestLoadFiresNoOnApplied: Load fires no OnApplied hook, and a Rescan that
// finds nothing new fires none either.
func TestLoadFiresNoOnApplied(t *testing.T) {
	files := newMemFiles()
	for range 3 {
		putEntry(t, files, signedContract(t, newKey(), newKey(), 1))
	}
	s := New(files, testKinds(), verifyContract, acceptAll)
	l := logHooks(s)

	if err := s.Load(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}
	if err := s.Rescan(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}
	if s.Head() != 3 || len(l.calls) != 0 {
		t.Errorf("head %v, hooks %q; want 3, none", s.Head(), l.calls)
	}
}

// BenchmarkIsMember reads IsMember over a set of 10k contracts that are no
// Membership, one user-issued Membership and a chain of three node-issued
// links, from the index and from a scan, for the user-issued member and for
// the deepest node of the chain.
func BenchmarkIsMember(b *testing.B) {
	u, m, x, y := newKey(), newKey(), newKey(), newKey()
	s := New(newMemFiles(), testKinds(), func(astral.Object) error { return nil }, acceptAll)
	ctx := astral.NewContext(nil)
	base := time.Now().Add(time.Hour)
	for i := range 10_000 {
		c := &auth.Contract{
			Issuer:    x.id,
			Subject:   y.id,
			Permits:   []*auth.Permit{{Action: astral.String8(otherAction)}},
			ExpiresAt: astral.Time(base.Add(time.Duration(i) * time.Second)),
		}
		if _, err := s.Add(ctx, &auth.SignedContract{Contract: c}); err != nil {
			b.Fatal(err)
		}
	}
	c := &auth.Contract{
		Issuer:    u.id,
		Subject:   m.id,
		Permits:   []*auth.Permit{{Action: astral.String8(memberAction)}},
		ExpiresAt: astral.Time(base),
	}
	if _, err := s.Add(ctx, &auth.SignedContract{Contract: c}); err != nil {
		b.Fatal(err)
	}
	issuer, tip := u.id, newKey().id
	for range MaxNodeLinks {
		subject := newKey().id
		addChainLink(b, s, issuer, subject, base, manageSwarmAction)
		issuer = subject
	}
	addChainLink(b, s, issuer, tip, base)

	for name, view := range map[string]View{"index": s, "scan": scanView{s}} {
		for who, id := range map[string]*astral.Identity{"user-issued": m.id, "chain": tip} {
			b.Run(name+"/"+who, func(b *testing.B) {
				for b.Loop() {
					if !IsMember(view, u.id, id) {
						b.Fatal("not a member")
					}
				}
			})
		}
	}
}

// addChainLink adds to s, unsigned, the Membership issuer gives subject and
// a management contract of each of actions, all expiring at until.
func addChainLink(b *testing.B, s *Store, issuer, subject *astral.Identity, until time.Time, actions ...string) {
	b.Helper()
	m, err := user.NewMembershipUntil(issuer, subject, nil, astral.Time(until))
	if err != nil {
		b.Fatal(err)
	}
	contracts := []*auth.Contract{m}
	for _, action := range actions {
		c, err := user.NewManagementContract(issuer, subject, action, astral.Time(until))
		if err != nil {
			b.Fatal(err)
		}
		contracts = append(contracts, c)
	}
	for _, c := range contracts {
		if _, err := s.Add(astral.NewContext(nil), &auth.SignedContract{Contract: c}); err != nil {
			b.Fatal(err)
		}
	}
}
