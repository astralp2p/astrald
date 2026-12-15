package user

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// banModule builds a Module with a bare SwarmState to hold bans, with issuer
// set as the active contract's issuer so the expelled guard can run.
func banModule(t testing.TB, issuer *astral.Identity) *Module {
	t.Helper()
	mod := &Module{db: testDB(t), swarmState: bareStore(), now: time.Now}
	mod.kinds = mod.newSwarmKinds(nil)
	// seed the active-contract store directly; the tree.Value is unbound in tests,
	// so Set updates its local cache and ActiveContract() reads it back.
	err := mod.config.ActiveContract.Set(nil, &auth.SignedContract{Contract: &auth.Contract{Issuer: issuer}})
	if err != nil {
		t.Fatalf("seed active contract: %v", err)
	}
	return withoutBans(mod)
}

// TestModule_isExpelled covers the guard's decision: a subject reads as expelled
// only for the issuer that banned it.
func TestModule_isExpelled(t *testing.T) {
	issuer := astral.GenerateIdentity()
	banned := astral.GenerateIdentity()
	allowed := astral.GenerateIdentity()

	mod := banModule(t, issuer)
	seedBans(t, mod, sampleSigned(issuer, banned))

	if !mod.isExpelled(issuer, banned) {
		t.Error("banned subject not reported as expelled")
	}
	if mod.isExpelled(issuer, allowed) {
		t.Error("un-banned subject reported as expelled")
	}
	// a ban is scoped to its issuer; another issuer's swarm is unaffected
	if mod.isExpelled(astral.GenerateIdentity(), banned) {
		t.Error("ban leaked across issuers")
	}
}

// pushed is one push a targetPusher recorded.
type pushed struct {
	target *astral.Identity
	obj    astral.Object
}

// targetPusher records every push and answers it with nil.
type targetPusher struct {
	objectsmod.Module
	pushes chan pushed
}

func (p *targetPusher) Push(_ *astral.Context, target *astral.Identity, obj astral.Object) error {
	p.pushes <- pushed{target: target, obj: obj}
	return nil
}

// forgingCrypto signs with a signature the fixtures refuse.
type forgingCrypto struct{ markerCrypto }

func (forgingCrypto) Sign(*astral.Context, *crypto.PublicKey, crypto.SignableTextObject) (*crypto.Signature, error) {
	return forgedSig(), nil
}

// TestExpelAddsExpulsionToStore: Expel adds the ban it answers to SwarmState,
// and the store's hook records the ban, refuses the subject and closes its
// links before the push to the subject starts.
func TestExpelAddsExpulsionToStore(t *testing.T) {
	subject := astral.GenerateIdentity()
	f, steps := orderedFixture(t, subject)
	f.mod.Deps.Crypto = signingCrypto{}

	signed, err := f.mod.Expel(astral.NewContext(nil), subject)
	if err != nil {
		t.Fatalf("Expel: %v", err)
	}

	stored, ok := f.mod.swarmState.Get(mustID(t, signed))
	if !ok {
		t.Fatal("the swarm state lacks the ban Expel answered")
	}
	ban, _ := stored.(*user.SignedExpulsion)
	if ban.IsNil() || !ban.Subject.IsEqual(subject) || !ban.Issuer.IsEqual(f.userID) {
		t.Fatalf("the swarm state holds %v; want the user's ban of %v", stored, subject)
	}
	if head := f.mod.swarmState.Head(); head != 1 {
		t.Fatalf("the swarm state holds %d entries; want the ban alone", head)
	}
	if bans := expulsionsOf(f.mod.swarmState); len(bans) != 1 || bans[0] != stored {
		t.Fatalf("the swarm state lists the bans %v; want the ban of %v", bans, subject)
	}
	if !f.mod.isBanned(subject) {
		t.Fatal("the subject is not banned")
	}
	requireSteps(t, steps, "close", "push", "enforce")
}

// TestExpelPushesToSubjectOnly: Expel pushes the ban to the subject alone; the
// members of the swarm pull it from SwarmState.
func TestExpelPushesToSubjectOnly(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())
	pusher := &targetPusher{pushes: make(chan pushed, testPushBuffer)}
	f.mod.Deps.Objects = pusher
	f.mod.Deps.Crypto = signingCrypto{}
	f.addSibling()
	f.addSibling()
	subject := f.addSibling()

	signed, err := f.mod.Expel(astral.NewContext(nil), subject)
	if err != nil {
		t.Fatalf("Expel: %v", err)
	}

	select {
	case p := <-pusher.pushes:
		if !p.target.IsEqual(subject) || p.obj != signed {
			t.Fatalf("pushed %v to %v; want the ban to the subject %v", p.obj, p.target, subject)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the ban was not pushed to the subject")
	}
	select {
	case p := <-pusher.pushes:
		t.Fatalf("pushed %v to %v; want one push, to the subject", p.obj, p.target)
	case <-time.After(quiet):
	}
}

// TestExpelStopsWhenTheStoreRefuses: a ban that SwarmState refuses is neither
// recorded nor pushed, and Expel answers the refusal.
func TestExpelStopsWhenTheStoreRefuses(t *testing.T) {
	subject := astral.GenerateIdentity()
	f, steps := orderedFixture(t, subject)
	f.mod.Deps.Crypto = forgingCrypto{}

	if _, err := f.mod.Expel(astral.NewContext(nil), subject); !errors.Is(err, swarmstate.ErrRejected) {
		t.Fatalf("Expel err = %v; want %v", err, swarmstate.ErrRejected)
	}
	if head := f.mod.swarmState.Head(); head != 0 {
		t.Fatalf("the swarm state holds %d entries; want none", head)
	}
	if f.mod.isBanned(subject) {
		t.Fatal("a refused ban entered the ban set")
	}
	requireSteps(t, steps)
}

// TestNonIssuerLinkedToSubjectPushesExpulsionOnAdded: a member that holds a
// link with the subject when the subject's ban enters its SwarmState, as the
// sync adds it, closes its links with the subject, pushes the ban to it once,
// and refuses the subject once it answered. A member with no link with the
// subject pushes nothing (TestMemberRefusesTheSubjectAfterItAnswersOnANewLink).
func TestNonIssuerLinkedToSubjectPushesExpulsionOnAdded(t *testing.T) {
	subject := astral.GenerateIdentity()
	f, steps := orderedFixture(t, subject)

	if _, err := f.mod.swarmState.Add(f.mod.ctx, sampleSignedValid(f.userID, subject)); err != nil {
		t.Fatalf("Add the ban: %v", err)
	}

	requireSteps(t, steps, "close", "push", "enforce")
	requireRefused(t, f.mod, subject)
}

// TestPushToSubjectOnlyOncePerLink: on the issuing node, linked with the
// subject, the store's hook and Expel push the ban once between them, and a
// second expel of the subject and a second add of the first ban push nothing
// more.
func TestPushToSubjectOnlyOncePerLink(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())
	pusher := &targetPusher{pushes: make(chan pushed, testPushBuffer)}
	f.mod.Deps.Objects = pusher
	f.mod.Deps.Crypto = signingCrypto{}
	subject := f.addSibling()
	f.nodes.linked = []*astral.Identity{subject}
	ctx := astral.NewContext(nil)

	first, err := f.mod.Expel(ctx, subject)
	if err != nil {
		t.Fatalf("Expel: %v", err)
	}
	select {
	case p := <-pusher.pushes:
		if !p.target.IsEqual(subject) || *mustID(t, p.obj) != *mustID(t, first) {
			t.Fatalf("pushed %v to %v; want the ban to the subject %v", p.obj, p.target, subject)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the ban was not pushed to the subject")
	}

	if _, err = f.mod.Expel(ctx, subject); err != nil {
		t.Fatalf("Expel again: %v", err)
	}
	if _, err = f.mod.swarmState.Add(ctx, first); err != nil {
		t.Fatalf("Add the first ban again: %v", err)
	}
	select {
	case p := <-pusher.pushes:
		t.Fatalf("pushed %v to %v; want one push in all", p.obj, p.target)
	case <-time.After(quiet):
	}
}

// markedHolderLinks returns, marker-signed, the Membership and the
// ManageSwarmAction contract issuer gives node, both ending after validity.
func markedHolderLinks(t *testing.T, issuer, node *astral.Identity, validity time.Duration) []*auth.SignedContract {
	t.Helper()
	m := membershipContract(t, issuer, node, validity)
	ms := powerContract(t, issuer, node, manageSwarmAction, validity)
	// why: a management contract rests on a Membership of its subject that
	// lasts as long.
	ms.ExpiresAt = m.ExpiresAt
	return []*auth.SignedContract{marked(m), marked(ms)}
}

// seedAll seeds (seedContract) each contract and fails t when the set
// refuses one.
func (f *receiverFixture) seedAll(t *testing.T, contracts ...*auth.SignedContract) {
	t.Helper()
	for _, sc := range contracts {
		if !f.seedContract(sc) {
			t.Fatalf("the swarm state refused the contract from %v to %v", sc.Issuer, sc.Subject)
		}
	}
}

// drainClosed returns the nodes whose links were closed until none is closed
// within quiet.
func drainClosed(n *recordingNodes) (closed []*astral.Identity) {
	for {
		select {
		case id := <-n.closed:
			closed = append(closed, id)
		case <-time.After(quiet):
			return closed
		}
	}
}

// sameIdentities reports whether got and want hold the same identities in any
// order.
func sameIdentities(got, want []*astral.Identity) bool {
	if len(got) != len(want) {
		return false
	}
	for _, w := range want {
		if !slicesContainsIdentity(got, w) {
			return false
		}
	}
	return true
}

// TestExpellingIssuerPushesToLinkedDescendants: when the user's ban of the
// holder a enters SwarmState, the node closes its links with a and with every
// node below it, c, d and e, pushes the ban once to each of them it was linked
// with, and refuses only a's links once a answered. A member with a Membership
// the user issued keeps its links and gets nothing (c4_voided).
func TestExpellingIssuerPushesToLinkedDescendants(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())
	pusher := f.withBanPusher()
	a, c, d, e := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	f.seedAll(t, markedHolderLinks(t, f.userID, a, 2*time.Hour)...)
	f.seedAll(t, markedHolderLinks(t, a, c, 90*time.Minute)...)
	f.seedAll(t, marked(membershipContract(t, c, d, time.Hour)), marked(membershipContract(t, a, e, time.Hour)))
	kept := f.addSibling()
	f.nodes.linked = []*astral.Identity{a, c, d, kept}

	if _, err := f.mod.swarmState.Add(f.mod.ctx, sampleSignedValid(f.userID, a)); err != nil {
		t.Fatalf("Add the ban: %v", err)
	}

	var targets []*astral.Identity
	for _, p := range collectBanPushes(t, pusher, 3, quiet) {
		if !p.subject.IsEqual(a) {
			t.Fatalf("pushed the ban on %v to %v; want the ban on a", p.subject, p.target)
		}
		targets = append(targets, p.target)
	}
	if !sameIdentities(targets, []*astral.Identity{a, c, d}) {
		t.Fatalf("pushed the ban to %v; want a, c and d, each once", targets)
	}
	if closed := drainClosed(f.nodes); !sameIdentities(closed, []*astral.Identity{a, c, d, e}) {
		t.Fatalf("closed the links with %v; want a, c, d and e", closed)
	}
	if got := f.nodes.enforced.Load(); got != 1 {
		t.Fatalf("EnforceLinkPolicy ran %d times; want once, at a's answer", got)
	}
	requireRefused(t, f.mod, a)
	for _, id := range []*astral.Identity{c, d, kept} {
		requireAdmitted(t, f.mod, id)
	}
}

// TestVoidedNodeLeavesOnAncestorExpulsion: a node the holder brought in
// accepts the pushed ban of the holder by the user, and leaves the swarm: its
// active contract and its swarm user are cleared.
func TestVoidedNodeLeavesOnAncestorExpulsion(t *testing.T) {
	f, _ := newClaimFixture(t)
	u, holder := astral.GenerateIdentity(), astral.GenerateIdentity()
	chain, m := holderJoin(t, u, holder, f.nodeID)
	if err := f.mod.claim(f.mod.ctx, chain, m); err != nil {
		t.Fatalf("claim: %v", err)
	}

	drop := &recordingDrop{sender: holder, object: sampleSignedValid(u, holder)}
	if err := f.mod.ReceiveObject(drop); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}
	if got := drop.accepted(); len(got) != 1 || !got[0] {
		t.Fatalf("Accept calls %v; want the ban accepted once", got)
	}
	if f.mod.banOf(u, holder) == nil {
		t.Fatal("the node holds no ban of the holder")
	}
	if ac := f.mod.ActiveContract(); ac != nil {
		t.Fatal("the node below the expelled holder keeps its active contract")
	}
	f.mod.onActiveContractChanged(f.mod.ActiveContract())
	if got := f.mod.config.User.Get(); got != nil {
		t.Fatalf("Config.User = %v after the leave; want none", got)
	}
}

// TestReceiveExpulsionRefusesUnrelatedAncestor: a node the holder brought in
// refuses a pushed ban of the user that voids it not: of another holder, or of
// a node that holder brought in; and a ban the holder signed. It stays in the
// swarm and adds none of them.
func TestReceiveExpulsionRefusesUnrelatedAncestor(t *testing.T) {
	f, _ := newClaimFixture(t)
	u, holder, other, below := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	chain, m := holderJoin(t, u, holder, f.nodeID)
	if err := f.mod.claim(f.mod.ctx, chain, m); err != nil {
		t.Fatalf("claim: %v", err)
	}
	for _, sc := range append(markedHolderLinks(t, u, other, 2*time.Hour), marked(membershipContract(t, other, below, time.Hour))) {
		if _, err := f.mod.swarmState.Add(f.mod.ctx, sc); err != nil {
			t.Fatalf("add the contract from %v to %v: %v", sc.Issuer, sc.Subject, err)
		}
	}

	for name, ban := range map[string]*user.SignedExpulsion{
		"another holder":              sampleSignedValid(u, other),
		"a node below another holder": sampleSignedValid(u, below),
		"a ban the holder signed":     sampleSignedValid(holder, f.nodeID),
	} {
		drop := &recordingDrop{sender: holder, object: ban}
		if err := f.mod.ReceiveObject(drop); err != nil {
			t.Fatalf("%s: ReceiveObject: %v", name, err)
		}
		if got := drop.accepted(); len(got) != 0 {
			t.Errorf("%s: Accept calls %v; want none", name, got)
		}
		if f.mod.swarmState.Has(mustID(t, ban)) {
			t.Errorf("%s: the set holds the ban", name)
		}
	}
	if f.mod.ActiveContract() == nil {
		t.Fatal("the node left the swarm")
	}
}

// TestSettleLeavesWhenVoidedAtLoad: at load, a stored ban of another member
// leaves the node in the swarm, and a stored ban of the holder its Membership
// rests on makes it leave.
func TestSettleLeavesWhenVoidedAtLoad(t *testing.T) {
	f, _ := newClaimFixture(t)
	u, holder, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	chain, m := holderJoin(t, u, holder, f.nodeID)
	if err := f.mod.claim(f.mod.ctx, chain, m); err != nil {
		t.Fatalf("claim: %v", err)
	}
	f.files.put(t, marked(membershipContract(t, u, member, time.Hour)))
	f.files.put(t, sampleSignedValid(u, member))

	f.mod.loadSwarmState()
	if f.mod.banOf(u, member) == nil {
		t.Fatal("the ban set lacks the ban of the member")
	}
	if f.mod.ActiveContract() == nil {
		t.Fatal("a stored ban of another member made the node leave")
	}

	f.files.put(t, sampleSignedValid(u, holder))
	f.mod.loadSwarmState()
	if f.mod.ActiveContract() != nil {
		t.Fatal("the node below the expelled holder keeps its active contract at load")
	}
}

// TestVoidedNodeGetsBanAtLinkUp: a node below an expelled holder that was
// offline when the ban entered SwarmState gets the ban that voids it at its
// next link, once; a member with a Membership the user issued gets nothing.
func TestVoidedNodeGetsBanAtLinkUp(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())
	pusher := f.withBanPusher()
	a, c := astral.GenerateIdentity(), astral.GenerateIdentity()
	f.seedAll(t, markedHolderLinks(t, f.userID, a, 2*time.Hour)...)
	f.seedAll(t, marked(membershipContract(t, a, c, time.Hour)))
	member := f.addSibling()
	f.seedBan(a)

	if err := f.mod.ReceiveObject(localLinkEvent(f, member, 1)); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}
	collectBanPushes(t, pusher, 0, quiet)

	for _, linkCount := range []int{1, 2} {
		if err := f.mod.ReceiveObject(localLinkEvent(f, c, linkCount)); err != nil {
			t.Fatalf("ReceiveObject: %v", err)
		}
	}
	pushes := collectBanPushes(t, pusher, 1, quiet)
	if !pushes[0].target.IsEqual(c) || !pushes[0].subject.IsEqual(a) {
		t.Fatalf("pushed the ban on %v to %v; want the ban on a to c", pushes[0].subject, pushes[0].target)
	}
	if got := f.nodes.enforced.Load(); got != 0 {
		t.Fatalf("EnforceLinkPolicy ran %d times; want none, c is not banned", got)
	}
	requireAdmitted(t, f.mod, c)
}
