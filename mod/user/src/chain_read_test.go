package user

import (
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// holderLink returns, unsigned, the Membership issuer gives subject and a
// management contract of each of powers, all expiring after validity.
//
// note: SwarmState holds a node-issued Membership only while its issuer's
// contracts last as long (swarmstate.Memberships), so each link below a
// holder gets a shorter validity than the link above it.
func holderLink(t testing.TB, issuer, subject *astral.Identity, validity time.Duration, powers ...string) []*auth.SignedContract {
	t.Helper()
	list := []*auth.SignedContract{memberContractFor(t, issuer, subject, validity)}
	for _, action := range powers {
		list = append(list, powerFor(t, issuer, subject, action, validity))
	}
	return list
}

// requireEventsAnyOrder fails unless the recorded events, which it forgets,
// are want in any order.
func (e *memberEnv) requireEventsAnyOrder(t *testing.T, want ...astral.Object) {
	t.Helper()
	got := e.events.take()
	if len(got) != len(want) {
		t.Fatalf("events %v; want %v in any order", got, want)
	}
	for _, w := range want {
		i := slices.IndexFunc(got, func(g astral.Object) bool { return sameEvent(g, w) })
		if i < 0 {
			t.Fatalf("events %v; want %v in any order", got, want)
		}
		got = slices.Delete(got, i, i+1)
	}
}

// TestIsSwarmMemberReadsChain: a node whose Membership a ManageSwarmAction
// holder issued is a member while the chain to the user has at most three
// node-issued links; a fourth link, or a Membership of an issuer without
// ManageSwarmAction, makes none.
func TestIsSwarmMemberReadsChain(t *testing.T) {
	e := newMemberEnv(t)
	u := e.issuer
	a, b, c, d, past, plain, child := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(),
		astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	e.add(t, holderLink(t, u, a, time.Hour, manageSwarmAction)...)
	e.add(t, holderLink(t, a, b, 50*time.Minute, manageSwarmAction)...)
	e.add(t, holderLink(t, b, c, 40*time.Minute, manageSwarmAction)...)
	e.add(t, holderLink(t, c, d, 30*time.Minute, manageSwarmAction)...)
	e.add(t, holderLink(t, d, past, 20*time.Minute)...)
	e.add(t, holderLink(t, u, plain, time.Hour)...)
	e.add(t, holderLink(t, plain, child, 50*time.Minute)...)

	for _, row := range []struct {
		name string
		id   *astral.Identity
		want bool
	}{
		{"user-issued", a, true},
		{"one node-issued link", b, true},
		{"two node-issued links", c, true},
		{"three node-issued links", d, true},
		{"four node-issued links", past, false},
		{"issued by a member without ManageSwarmAction", child, false},
	} {
		if got := e.mod.IsSwarmMember(row.id); got != row.want {
			t.Errorf("%s: IsSwarmMember = %v; want %v", row.name, got, row.want)
		}
	}
	want := []*astral.Identity{a, b, c, d, plain}
	if got := e.mod.LocalSwarm(); !slices.EqualFunc(got, want, (*astral.Identity).IsEqual) {
		t.Errorf("LocalSwarm = %v; want a, b, c, d and the plain member", got)
	}
}

// TestActiveNodeContractsListsCountingChain: ActiveNodeContracts lists the
// Memberships a holder issued that count, in insertion order, and not those
// whose issuer holds no ManageSwarmAction.
func TestActiveNodeContractsListsCountingChain(t *testing.T) {
	e := newMemberEnv(t)
	a, b, plain, child := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	holder := holderLink(t, e.issuer, a, time.Hour, manageSwarmAction)
	below := memberContractFor(t, a, b, 50*time.Minute)
	member := memberContractFor(t, e.issuer, plain, time.Hour)
	e.add(t, holder...)
	e.add(t, below, member, memberContractFor(t, plain, child, 50*time.Minute))

	contracts, err := e.mod.ActiveNodeContracts()
	if err != nil {
		t.Fatal(err)
	}
	if want := []*auth.SignedContract{holder[0], below, member}; !slices.EqualFunc(contracts, want, sameContract(t)) {
		t.Errorf("ActiveNodeContracts subjects = %v; want a, b and the plain member", subjects(contracts))
	}
}

// TestHoldsCountsHolderIssuedManagement: a node whose Membership and
// management contracts holders issued holds the power while each chain has
// at most three node-issued links, the Membership's chain included.
func TestHoldsCountsHolderIssuedManagement(t *testing.T) {
	e := newMemberEnv(t)
	u := e.issuer
	a, b, c, d := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	far, farMember := astral.GenerateIdentity(), astral.GenerateIdentity()
	e.add(t, holderLink(t, u, a, time.Hour, manageSwarmAction)...)
	e.add(t, holderLink(t, a, b, 50*time.Minute, manageSwarmAction, manageUserDataAction)...)
	e.add(t, holderLink(t, b, c, 40*time.Minute, manageSwarmAction)...)
	e.add(t, holderLink(t, c, d, 30*time.Minute, manageSwarmAction)...)
	// why: far's Membership counts and its power is a fourth link; farMember's
	// power counts and its Membership is a fourth link.
	e.add(t, memberContractFor(t, u, far, time.Hour), powerFor(t, d, far, manageSwarmAction, 20*time.Minute))
	e.add(t, memberContractFor(t, d, farMember, 20*time.Minute), powerFor(t, u, farMember, manageSwarmAction, 10*time.Minute))

	for _, row := range []struct {
		name   string
		id     *astral.Identity
		action string
		want   bool
	}{
		{"one link, ManageSwarmAction", b, manageSwarmAction, true},
		{"one link, ManageUserDataAction", b, manageUserDataAction, true},
		{"two links", c, manageSwarmAction, true},
		{"three links", d, manageSwarmAction, true},
		{"a power on a fourth link", far, manageSwarmAction, false},
		{"a Membership on a fourth link", farMember, manageSwarmAction, false},
	} {
		if got := e.mod.Holds(row.id, row.action); got != row.want {
			t.Errorf("%s: Holds = %v; want %v", row.name, got, row.want)
		}
	}
}

// TestManageSwarmUntilCutAtMembership: the bound of this node's links ends
// with its Membership when that ends before its ManageSwarmAction contract.
func TestManageSwarmUntilCutAtMembership(t *testing.T) {
	e := newMemberEnv(t)
	self := e.mod.node.Identity()
	m := memberContractFor(t, e.issuer, self, time.Hour)
	e.add(t, m, powerFor(t, e.issuer, self, manageSwarmAction, 2*time.Hour))

	if until := e.mod.manageSwarmUntil(); !until.Time().Equal(m.ExpiresAt.Time()) {
		t.Errorf("manageSwarmUntil = %v; want the end of the Membership %v", until, m.ExpiresAt)
	}
}

// TestChildLeavesAtIssuerMembershipExpiry: a Membership a holder issued,
// bound by the holder's Membership, stops counting when that expires; the
// pass wakes then and the child leaves with the holder, one Left each.
//
// note: admission nests the child's expiry within its issuer's contracts
// (issuerRooted), so the child lapses by its own expiry at that moment, and
// the cut of issuedUntil at the issuer's expiry is redundant here. The test
// holds the observer's wake and its events; TestExpellingIssuerVoidsItsChain
// holds the cut at an issuer's expulsion.
func TestChildLeavesAtIssuerMembershipExpiry(t *testing.T) {
	e := newMemberEnv(t)
	a, c := astral.GenerateIdentity(), astral.GenerateIdentity()
	ma := memberContractFor(t, e.issuer, a, time.Minute)
	child := memberContractFor(t, a, c, time.Hour)
	child.ExpiresAt = ma.ExpiresAt
	e.add(t, ma, powerFor(t, e.issuer, a, manageSwarmAction, time.Hour), child)
	e.mod.recordSwarm()

	wake := e.observe()
	if !wake.Equal(ma.ExpiresAt.Time()) {
		t.Fatalf("wake %v; want the expiry of the holder's Membership %v", wake, ma.ExpiresAt.Time())
	}
	e.clock.set(wake)
	e.observe()
	e.requireEventsAnyOrder(t, left(a), left(c))
	if e.mod.IsSwarmMember(c) {
		t.Error("the child is a member after its issuer's Membership expired")
	}
	e.observe()
	e.requireEvents(t)
}

// TestChildLeavesAtIssuerManageSwarmExpiry: a Membership a holder issued,
// bound by the holder's ManageSwarmAction, stops counting when that expires;
// the pass wakes then, the child leaves, and the holder stays with its power
// changed.
//
// note: as in TestChildLeavesAtIssuerMembershipExpiry, the child lapses by
// its own expiry, which admission nests within the issuer's contract.
func TestChildLeavesAtIssuerManageSwarmExpiry(t *testing.T) {
	e := newMemberEnv(t)
	a, c := astral.GenerateIdentity(), astral.GenerateIdentity()
	power := powerFor(t, e.issuer, a, manageSwarmAction, time.Minute)
	child := memberContractFor(t, a, c, time.Minute)
	child.ExpiresAt = power.ExpiresAt
	e.add(t, memberContractFor(t, e.issuer, a, time.Hour), power, child)
	e.mod.recordSwarm()

	wake := e.observe()
	if !wake.Equal(power.ExpiresAt.Time()) {
		t.Fatalf("wake %v; want the expiry of the holder's ManageSwarmAction %v", wake, power.ExpiresAt.Time())
	}
	e.clock.set(wake)
	e.observe()
	e.requireEvents(t, left(c), powerChanged(a))
	e.observe()
	e.requireEvents(t)
}

// TestOwnMembershipExpiryWakesForChild: the lapse of this node's Membership
// is no wake of its own, but a node this node brought in, bound by it, leaves
// with it, so the pass wakes then and not at this node's power's end.
func TestOwnMembershipExpiryWakesForChild(t *testing.T) {
	e := newMemberEnv(t)
	self, c := e.mod.node.Identity(), astral.GenerateIdentity()
	own := memberContractFor(t, e.issuer, self, time.Minute)
	child := memberContractFor(t, self, c, time.Minute)
	child.ExpiresAt = own.ExpiresAt
	e.add(t, own, powerFor(t, e.issuer, self, manageSwarmAction, time.Hour), child)
	e.mod.recordSwarm()

	if wake := e.observe(); !wake.Equal(own.ExpiresAt.Time()) {
		t.Fatalf("wake %v; want the expiry of this node's Membership %v", wake, own.ExpiresAt.Time())
	}
}

// TestExpellingIssuerVoidsItsChain: expelling a holder voids at read every
// node below it: they leave the swarm, hold no power, and each emits one
// SwarmMemberLeft.
func TestExpellingIssuerVoidsItsChain(t *testing.T) {
	e := newMemberEnv(t)
	a, c, d, kept := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	e.add(t, holderLink(t, e.issuer, a, time.Hour, manageSwarmAction)...)
	e.add(t, holderLink(t, a, c, 50*time.Minute, manageSwarmAction)...)
	e.add(t, holderLink(t, c, d, 40*time.Minute)...)
	e.add(t, holderLink(t, e.issuer, kept, time.Hour)...)
	e.mod.recordSwarm()

	seedBans(t, e.mod, sampleSigned(e.issuer, a))
	e.observe()
	e.requireEventsAnyOrder(t, left(a), left(c), left(d))

	if got := e.mod.LocalSwarm(); !slices.EqualFunc(got, []*astral.Identity{kept}, (*astral.Identity).IsEqual) {
		t.Errorf("LocalSwarm = %v; want the user-issued member alone", got)
	}
	if e.mod.Holds(c, manageSwarmAction) {
		t.Error("a node below the expelled holder holds ManageSwarmAction")
	}
	e.observe()
	e.requireEvents(t)
}

// TestMembershipInIgnoresVoidedChain: membershipIn finds a Membership a
// holder issued while the holder's chain counts, also for an expelled
// subject, and none once a holder above it is expelled.
func TestMembershipInIgnoresVoidedChain(t *testing.T) {
	userID := astral.GenerateIdentity()
	ctx := astral.NewContext(nil)
	add := func(t *testing.T, mod *Module, contracts ...*auth.SignedContract) {
		t.Helper()
		for _, sc := range contracts {
			if _, err := mod.swarmState.Add(ctx, sc); err != nil {
				t.Fatal(err)
			}
		}
	}

	t.Run("counting chain", func(t *testing.T) {
		mod := banModule(t, userID)
		a, c := astral.GenerateIdentity(), astral.GenerateIdentity()
		add(t, mod, holderLink(t, userID, a, time.Hour, manageSwarmAction)...)
		add(t, mod, memberContractFor(t, a, c, 50*time.Minute))
		seedBans(t, mod, sampleSigned(userID, c))
		if mod.membershipIn(userID, c, time.Now()) == nil {
			t.Error("found no Membership of a holder's child")
		}
	})
	t.Run("expelled holder", func(t *testing.T) {
		mod := banModule(t, userID)
		a, c := astral.GenerateIdentity(), astral.GenerateIdentity()
		add(t, mod, holderLink(t, userID, a, time.Hour, manageSwarmAction)...)
		add(t, mod, memberContractFor(t, a, c, 50*time.Minute))
		seedBans(t, mod, sampleSigned(userID, a))
		if m := mod.membershipIn(userID, c, time.Now()); m != nil {
			t.Errorf("found %v below an expelled holder", mustID(t, m))
		}
	})
	t.Run("expelled holder above the issuer", func(t *testing.T) {
		mod := banModule(t, userID)
		a, b, c := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
		add(t, mod, holderLink(t, userID, a, time.Hour, manageSwarmAction)...)
		add(t, mod, holderLink(t, a, b, 50*time.Minute, manageSwarmAction)...)
		add(t, mod, memberContractFor(t, b, c, 40*time.Minute))
		seedBans(t, mod, sampleSigned(userID, a))
		if m := mod.membershipIn(userID, c, time.Now()); m != nil {
			t.Errorf("found %v two links below an expelled holder", mustID(t, m))
		}
	})
}
