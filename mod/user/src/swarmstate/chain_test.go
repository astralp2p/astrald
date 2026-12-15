package swarmstate

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// holderChain returns the entries of a chain of holders below the user u:
// the user gives the first of nodes a Membership and a ManageSwarmAction
// contract, and each node gives the next both, all expiring at until.
func holderChain(t *testing.T, u key, until time.Time, nodes ...key) []astral.Object {
	t.Helper()
	var entries []astral.Object
	issuer := u
	for _, n := range nodes {
		entries = append(entries, membershipUntil(t, issuer, n, until), management(t, issuer, n, manageSwarmAction, until))
		issuer = n
	}
	return entries
}

// addAll adds entries to s in order and fails t on the first error.
func addAll(t *testing.T, s *Store, entries ...astral.Object) {
	t.Helper()
	for i, obj := range entries {
		if _, err := s.Add(astral.NewContext(nil), obj); err != nil {
			t.Fatalf("add entry %v (%v): %v", i, obj.ObjectType(), err)
		}
	}
}

// TestChainOfThreeNodeLinksAccepted: a Membership and a ManageSwarmAction
// contract that rest on three node-issued links enter the set (c9_grant:
// user -> A -> B -> C -> D counts D).
func TestChainOfThreeNodeLinksAccepted(t *testing.T) {
	u, a, b, c, d := newKey(), newKey(), newKey(), newKey(), newKey()
	s := managementStore(u)
	addAll(t, s, holderChain(t, u, time.Now().Add(time.Hour), a, b, c, d)...)

	if !IsMember(s, u.id, d.id) {
		t.Error("the third node-issued link makes no member")
	}
}

// TestChainOfFourNodeLinksNotYet: a fourth node-issued link waits, whether it
// is a Membership or a management contract.
func TestChainOfFourNodeLinksNotYet(t *testing.T) {
	u, a, b, c, d, e := newKey(), newKey(), newKey(), newKey(), newKey(), newKey()
	until := time.Now().Add(time.Hour)
	s := managementStore(u)
	addAll(t, s, holderChain(t, u, until, a, b, c, d)...)
	addAll(t, s, membershipUntil(t, u, e, until))

	for name, sc := range map[string]*auth.SignedContract{
		"Membership":                     membershipUntil(t, d, newKey(), until),
		"ManageSwarmAction contract":     management(t, d, e, manageSwarmAction, until),
		"ManageUserDataAction contract":  management(t, d, e, manageUserDataAction, until),
		"Membership of a holder's child": membershipUntil(t, d, e, until),
	} {
		if _, err := s.Add(astral.NewContext(nil), sc); !errors.Is(err, ErrNotYet) {
			t.Errorf("%v on a fourth link: %v, want ErrNotYet", name, err)
		}
	}
}

// TestManagementOutlivingIssuerMembershipNotYet: a holder issues no
// management contract that outlives its own Membership, though its
// ManageSwarmAction contract lasts as long.
func TestManagementOutlivingIssuerMembershipNotYet(t *testing.T) {
	u, h, m := newKey(), newKey(), newKey()
	short, long := time.Now().Add(20*time.Minute), time.Now().Add(time.Hour)
	set := setOf(t,
		membershipUntil(t, u, h, short), management(t, u, h, manageSwarmAction, long),
		membershipUntil(t, u, m, long),
	)
	admit := AdmitAnchored(testKinds(), u.id, verifySig)

	if got := admit(set, management(t, h, m, manageUserDataAction, short.Add(time.Minute))); got != NotYet {
		t.Errorf("verdict %v, want NotYet", got)
	}
	if got := admit(set, management(t, h, m, manageUserDataAction, short)); got != Accept {
		t.Errorf("verdict as long as the issuer's Membership %v, want Accept", got)
	}
}

// TestIsMemberCountsNodeIssuedChain: a node-issued Membership makes a member
// whatever the clock and the expulsions say, as a user-issued one does.
func TestIsMemberCountsNodeIssuedChain(t *testing.T) {
	u, a, b, c := newKey(), newKey(), newKey(), newKey()
	past := time.Now().Add(-time.Hour)
	s := managementStore(u)
	addAll(t, s, holderChain(t, u, time.Now().Add(time.Hour), a, b)...)
	addAll(t, s, membershipUntil(t, b, c, past), expulsion(t, u, a.id), expulsion(t, u, c.id))

	for _, id := range []*astral.Identity{a.id, b.id, c.id} {
		if !IsMember(s, u.id, id) {
			t.Errorf("%v is no member", id)
		}
	}
	if got := Memberships(s, u.id, c.id); len(got) != 1 || !got[0].Issuer.IsEqual(b.id) {
		t.Errorf("Memberships of c = %v, want the one b issued", got)
	}
	if got := eachMembership(s, u.id); len(got) != 3 {
		t.Errorf("EachMembership lists %v Memberships, want 3", len(got))
	}
}

// TestRequestOfNodeIssuedMemberAccepted: a request a node-issued member files
// waits until its Membership arrives, then enters.
func TestRequestOfNodeIssuedMemberAccepted(t *testing.T) {
	u, a, b := newKey(), newKey(), newKey()
	until := time.Now().Add(time.Hour)
	s := managementStore(u)
	addAll(t, s, holderChain(t, u, until, a)...)
	req := contractRequest(t, b)

	if _, err := s.Add(astral.NewContext(nil), req); !errors.Is(err, ErrNotYet) {
		t.Fatalf("request before the Membership: %v, want ErrNotYet", err)
	}
	addAll(t, s, membershipUntil(t, a, b, until), req)
}

// TestChainOfIsRootFirstAndDeterministic: ChainOf lists, each once and root
// first, the contracts a Membership on three node-issued links rests on, so
// that a new set admits them in order and then the Membership; it answers the
// same on each call, and nil for a user-issued Membership and for one that
// rests on nothing.
func TestChainOfIsRootFirstAndDeterministic(t *testing.T) {
	u, a, b, c, d := newKey(), newKey(), newKey(), newKey(), newKey()
	until := time.Now().Add(time.Hour)
	entries := holderChain(t, u, until, a, b, c)
	tip := membershipUntil(t, c, d, until)
	s := managementStore(u)
	addAll(t, s, append(entries, tip)...)
	stored := Memberships(s, u.id, d.id)[0]

	chain := ChainOf(s, u.id, stored)
	if want := contractIDs(t, toContracts(entries)); !slices.Equal(contractIDs(t, chain), want) {
		t.Fatalf("ChainOf = %v, want %v", contractIDs(t, chain), want)
	}
	if again := ChainOf(s, u.id, stored); !slices.Equal(contractIDs(t, again), contractIDs(t, chain)) {
		t.Errorf("a second ChainOf = %v, want %v", contractIDs(t, again), contractIDs(t, chain))
	}

	fresh := managementStore(u)
	for _, sc := range chain {
		addAll(t, fresh, sc)
	}
	addAll(t, fresh, tip)

	if got := ChainOf(s, u.id, Memberships(s, u.id, a.id)[0]); got != nil {
		t.Errorf("ChainOf a user-issued Membership = %v, want nil", got)
	}
	if got := ChainOf(s, u.id, membershipUntil(t, d, newKey(), until)); got != nil {
		t.Errorf("ChainOf a Membership of a plain member = %v, want nil", got)
	}
}

// TestChainOfCarriesSubjectMembershipOfManagement: when the issuer's first
// Membership ends before its ManageSwarmAction contract, the chain also
// carries the Membership that the contract rests on, so a new set admits it.
func TestChainOfCarriesSubjectMembershipOfManagement(t *testing.T) {
	u, a, b := newKey(), newKey(), newKey()
	short, long := time.Now().Add(20*time.Minute), time.Now().Add(time.Hour)
	first, second := membershipUntil(t, u, a, short), membershipUntil(t, u, a, long)
	power := management(t, u, a, manageSwarmAction, long)
	tip := membershipUntil(t, a, b, short.Add(-time.Minute))
	s := managementStore(u)
	addAll(t, s, first, second, power, tip)

	chain := ChainOf(s, u.id, tip)
	if want := contractIDs(t, toContracts([]astral.Object{first, second, power})); !slices.Equal(contractIDs(t, chain), want) {
		t.Fatalf("ChainOf = %v, want %v", contractIDs(t, chain), want)
	}
	fresh := managementStore(u)
	for _, sc := range chain {
		addAll(t, fresh, sc)
	}
	addAll(t, fresh, tip)
}

// TestVoidedByCoversMembershipAndManageSwarmTrees: expelling a holder voids
// the nodes whose Membership it issued, through any depth, and the nodes
// whose Membership an issuer gave while it held ManageSwarmAction from the
// holder; a node with a user-issued Membership stays.
func TestVoidedByCoversMembershipAndManageSwarmTrees(t *testing.T) {
	u, a, b, c, d, e, f := newKey(), newKey(), newKey(), newKey(), newKey(), newKey(), newKey()
	until := time.Now().Add(time.Hour)
	s := managementStore(u)
	addAll(t, s, holderChain(t, u, until, a, b)...)
	addAll(t, s,
		membershipUntil(t, b, c, until),
		membershipUntil(t, u, d, until), management(t, a, d, manageSwarmAction, until),
		membershipUntil(t, d, e, until),
		membershipUntil(t, u, f, until),
	)

	got := VoidedBy(s, u.id, a.id, astral.Now(), nil)
	want := []*astral.Identity{a.id, b.id, c.id, e.id}
	if !slices.EqualFunc(got, want, (*astral.Identity).IsEqual) {
		t.Errorf("VoidedBy(a) = %v, want a, b, c, e", got)
	}
	if got := VoidedBy(s, u.id, f.id, astral.Now(), nil); !slices.EqualFunc(got, []*astral.Identity{f.id}, (*astral.Identity).IsEqual) {
		t.Errorf("VoidedBy(f) = %v, want f alone", got)
	}
	if !IsMember(s, u.id, c.id) {
		t.Error("VoidedBy changed the set")
	}

	// Voids asks of one node what VoidedBy lists; a node the set holds no
	// Membership of is not voided.
	for _, n := range []key{a, b, c, d, e, f, newKey()} {
		if got, want := Voids(s, u.id, a.id, n.id, astral.Now(), nil), slices.ContainsFunc(VoidedBy(s, u.id, a.id, astral.Now(), nil), n.id.IsEqual); got != want {
			t.Errorf("Voids(a, %v) = %v; want %v, as VoidedBy lists it", n.id, got, want)
		}
	}
}

// TestVoidedByKeepsNodeWithUserIssuedMembership: a node that also holds a
// Membership the user issued is not voided by its node issuer's expulsion.
func TestVoidedByKeepsNodeWithUserIssuedMembership(t *testing.T) {
	u, a, b := newKey(), newKey(), newKey()
	until := time.Now().Add(time.Hour)
	s := managementStore(u)
	addAll(t, s, holderChain(t, u, until, a)...)
	addAll(t, s, membershipUntil(t, a, b, until), membershipUntil(t, u, b, until))

	if got := VoidedBy(s, u.id, a.id, astral.Now(), nil); !slices.EqualFunc(got, []*astral.Identity{a.id}, (*astral.Identity).IsEqual) {
		t.Errorf("VoidedBy(a) = %v, want a alone", got)
	}
}

// TestVoidedByIgnoresExpiredMembership: a Membership the user issued that
// has expired at now keeps no node in the swarm, so expelling the holder that
// issued the node's Membership in force voids the node.
func TestVoidedByIgnoresExpiredMembership(t *testing.T) {
	u, a, c := newKey(), newKey(), newKey()
	soon, later := time.Now().Add(time.Hour), time.Now().Add(3*time.Hour)
	s := managementStore(u)
	addAll(t, s, holderChain(t, u, later, a)...)
	addAll(t, s, membershipUntil(t, u, c, soon), membershipUntil(t, a, c, later))
	now := astral.Time(time.Now().Add(2 * time.Hour))

	want := []*astral.Identity{a.id, c.id}
	if got := VoidedBy(s, u.id, a.id, now, nil); !slices.EqualFunc(got, want, (*astral.Identity).IsEqual) {
		t.Errorf("VoidedBy(a) after the user's Membership of c expired = %v, want a, c", got)
	}
	if !Voids(s, u.id, a.id, c.id, now, nil) {
		t.Error("Voids(a, c) after the user's Membership of c expired = false, want true")
	}
	if got := VoidedBy(s, u.id, a.id, astral.Now(), nil); !slices.EqualFunc(got, []*astral.Identity{a.id}, (*astral.Identity).IsEqual) {
		t.Errorf("VoidedBy(a) while the user's Membership of c is in force = %v, want a alone", got)
	}
}

// TestVoidedByIgnoresChainOfExpelledIssuer: a Membership a node issued keeps
// no node in the swarm once the user has expelled that issuer, so expelling
// the other holder that issued the node's Membership voids the node.
func TestVoidedByIgnoresChainOfExpelledIssuer(t *testing.T) {
	u, a, d, c := newKey(), newKey(), newKey(), newKey()
	until := time.Now().Add(time.Hour)
	s := managementStore(u)
	addAll(t, s, holderChain(t, u, until, d)...)
	addAll(t, s, holderChain(t, u, until, a)...)
	addAll(t, s, membershipUntil(t, d, c, until), membershipUntil(t, a, c, until))
	dExpelled := func(id *astral.Identity) bool { return id.IsEqual(d.id) }
	// why a too: a caller may hold the ban of a already, and a still counts.
	both := func(id *astral.Identity) bool { return id.IsEqual(d.id) || id.IsEqual(a.id) }

	want := []*astral.Identity{a.id, c.id}
	for name, expelled := range map[string]func(*astral.Identity) bool{"d": dExpelled, "d and a": both} {
		if got := VoidedBy(s, u.id, a.id, astral.Now(), expelled); !slices.EqualFunc(got, want, (*astral.Identity).IsEqual) {
			t.Errorf("VoidedBy(a) with %s banned = %v, want a, c", name, got)
		}
		if !Voids(s, u.id, a.id, c.id, astral.Now(), expelled) {
			t.Errorf("Voids(a, c) with %s banned = false, want true", name)
		}
	}
	if got := VoidedBy(s, u.id, a.id, astral.Now(), nil); !slices.EqualFunc(got, []*astral.Identity{a.id}, (*astral.Identity).IsEqual) {
		t.Errorf("VoidedBy(a) while d counts = %v, want a alone", got)
	}
}

// TestLoadResolvesDeepestChainReversed: Load admits a chain of three
// node-issued links listed deepest first, as a pull does in any order.
func TestLoadResolvesDeepestChainReversed(t *testing.T) {
	u, a, b, c, d := newKey(), newKey(), newKey(), newKey(), newKey()
	until := time.Now().Add(time.Hour)
	entries := append(holderChain(t, u, until, a, b, c), membershipUntil(t, c, d, until), contractRequest(t, d))
	files := &orderedFiles{memFiles: newMemFiles()}
	for i := len(entries) - 1; i >= 0; i-- {
		files.names = append(files.names, Name(*putEntry(t, files.memFiles, entries[i]), entries[i]))
	}
	s := New(files, testKinds(), verifyEntry, AdmitAnchored(testKinds(), u.id, verifySig))
	if err := s.Load(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}

	if s.Head() != uint64(len(entries)) {
		t.Errorf("Load indexed %v entries, want %v", s.Head(), len(entries))
	}
	if !IsMember(s, u.id, d.id) {
		t.Error("the deepest node is no member after Load")
	}
}

// TestAdmitChainIsOrderFree: AdmitChain admits a chain of three node-issued
// links and the Membership below it given deepest first, each once when a
// link repeats, and returns them in an order a new set admits; the result
// does not depend on the order given.
func TestAdmitChainIsOrderFree(t *testing.T) {
	u, a, b, c, d := newKey(), newKey(), newKey(), newKey(), newKey()
	until := time.Now().Add(time.Hour)
	links := append(toContracts(holderChain(t, u, until, a, b, c)), membershipUntil(t, c, d, until))
	reversed := slices.Clone(links)
	slices.Reverse(reversed)

	got, err := AdmitChain(u.id, append(reversed, links[0]))
	if err != nil {
		t.Fatalf("AdmitChain: %v", err)
	}
	if want := contractIDs(t, links); !slices.Equal(contractIDs(t, got), want) {
		t.Fatalf("AdmitChain = %v, want %v", contractIDs(t, got), want)
	}
	fresh := managementStore(u)
	for _, sc := range got {
		addAll(t, fresh, sc)
	}
}

// TestAdmitChainRefusesBrokenChain: AdmitChain answers ErrNotYet for a link
// that rests on nothing in the chain, a fourth node-issued link or a second
// root, and ErrRejected for a contract the rules refuse.
func TestAdmitChainRefusesBrokenChain(t *testing.T) {
	u, v, a, b, c, d, e := newKey(), newKey(), newKey(), newKey(), newKey(), newKey(), newKey()
	until := time.Now().Add(time.Hour)
	chain := toContracts(holderChain(t, u, until, a, b, c, d))

	for name, row := range map[string]struct {
		links []*auth.SignedContract
		want  error
	}{
		"a gap":                {[]*auth.SignedContract{chain[0], chain[2], chain[3]}, ErrNotYet},
		"a fourth node link":   {append(slices.Clone(chain), membershipUntil(t, d, e, until)), ErrNotYet},
		"a second root":        {[]*auth.SignedContract{chain[0], management(t, v, a, manageSwarmAction, until), membershipUntil(t, a, e, until)}, ErrNotYet},
		"a Membership to self": {[]*auth.SignedContract{chain[0], chain[1], membershipUntil(t, a, a, until)}, ErrRejected},
	} {
		if _, err := AdmitChain(u.id, row.links); !errors.Is(err, row.want) {
			t.Errorf("%s: AdmitChain = %v, want %v", name, err, row.want)
		}
	}
}

// toContracts returns the signed contracts among objs, in order.
func toContracts(objs []astral.Object) (list []*auth.SignedContract) {
	for _, obj := range objs {
		if sc, ok := obj.(*auth.SignedContract); ok {
			list = append(list, sc)
		}
	}
	return list
}
