package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

var seeObjectsType = auth.SeeObjectsAction{}.ObjectType()

func seeObjectsAction(actor *astral.Identity) *auth.SeeObjectsAction {
	return &auth.SeeObjectsAction{Action: auth.NewAction(actor)}
}

// TestTrustedSeesObjectsOnThisNodeOnly pins the Trusted clause of SeeObjects,
// registered alone on the real auth walk. A Trusted or Privileged node of this
// swarm reads objects as itself. A Member, an expelled or lapsed Trusted node,
// a Privileged node of another user's swarm and a stranger are refused. A
// see_objects contract that a Trusted or Privileged node signs gives its
// subject nothing, because the clause answers only for the caller.
//
// note: the ban set is loaded before the expulsion is stored, so the walk's
// ban veto does not refuse the expelled node and the clause itself must.
func TestTrustedSeesObjectsOnThisNodeOnly(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(mod.trustedSeeObjectsAuthorizer())
	privileged, trusted, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	expelled, lapsed, outsider := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	indexMembership(t, authority, userID, privileged, user.TierPrivilegedMember, time.Hour)
	indexMembership(t, authority, userID, trusted, user.TierTrusted, time.Hour)
	indexMembership(t, authority, userID, member, user.TierMember, time.Hour)
	indexMembership(t, authority, userID, expelled, user.TierTrusted, time.Hour)
	indexMembership(t, authority, userID, lapsed, user.TierTrusted, -time.Minute)
	indexMembership(t, authority, astral.GenerateIdentity(), outsider, user.TierPrivilegedMember, time.Hour)
	mod.refreshBans()
	if err := mod.db.StoreExpulsion(sampleSigned(userID, expelled)); err != nil {
		t.Fatalf("store expulsion: %v", err)
	}
	if mod.isBanned(expelled) {
		t.Fatal("the ban veto refuses the expelled node, so its cell does not reach the clause")
	}

	ctx := astral.NewContext(nil)
	for _, c := range []struct {
		name string
		id   *astral.Identity
		want bool
	}{
		{"a Privileged node", privileged, true},
		{"a Trusted node", trusted, true},
		{"a Member", member, false},
		{"an expelled Trusted node", expelled, false},
		{"a Trusted node whose membership lapsed", lapsed, false},
		{"a Privileged node of another user's swarm", outsider, false},
		{"a stranger", astral.GenerateIdentity(), false},
	} {
		if got := authority.Authorize(ctx, seeObjectsAction(c.id)); got != c.want {
			t.Errorf("%s: authorized %v; want %v", c.name, got, c.want)
		}
	}

	for name, signer := range map[string]*astral.Identity{"a Trusted node": trusted, "a Privileged node": privileged} {
		subject := astral.GenerateIdentity()
		indexPermit(t, authority, signer, subject, seeObjectsType, 0)
		if authority.Authorize(ctx, seeObjectsAction(subject)) {
			t.Errorf("a see_objects contract from %s authorized its subject", name)
		}
	}
}

// TestTrustedSeeObjectsContractCarriesWithoutNodeLocal is the control of the
// contract cells of TestTrustedSeesObjectsOnThisNodeOnly: the same clause
// registered without NodeLocal lets a contract from a Trusted node carry, so
// the refusal there comes from NodeLocal and not from the contract.
func TestTrustedSeeObjectsContractCarriesWithoutNodeLocal(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(authmod.Func[*auth.SeeObjectsAction](mod.AuthorizeTrustedSeeObjects))
	trusted, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	indexMembership(t, authority, userID, trusted, user.TierTrusted, time.Hour)
	indexPermit(t, authority, trusted, subject, seeObjectsType, 0)

	if !authority.Authorize(astral.NewContext(nil), seeObjectsAction(subject)) {
		t.Fatal("a see_objects contract from a Trusted node must carry when the clause is not NodeLocal")
	}
}

// TestMemberStillSeesUntilP1B pins what a Member keeps beside the Trusted
// clause: with both SeeObjects handlers registered as LoadDependencies
// registers them, a Member reads objects as itself, and a see_objects contract
// it signs carries. The Trusted clause refuses the Member, so both come from
// the member clause of AuthorizeSeeObjects.
//
// note: the change that removes that member clause deletes this test.
func TestMemberStillSeesUntilP1B(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(
		authmod.Func[*auth.SeeObjectsAction](mod.AuthorizeSeeObjects),
		mod.trustedSeeObjectsAuthorizer(),
	)
	member, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	indexMembership(t, authority, userID, member, user.TierMember, time.Hour)
	indexPermit(t, authority, member, app, seeObjectsType, 0)

	if mod.AuthorizeTrustedSeeObjects(nil, seeObjectsAction(member)) {
		t.Fatal("the Trusted clause admits a Member")
	}

	ctx := astral.NewContext(nil)
	if !authority.Authorize(ctx, seeObjectsAction(member)) {
		t.Error("a Member must still read objects as itself")
	}
	if !authority.Authorize(ctx, seeObjectsAction(app)) {
		t.Error("a see_objects contract from a Member must still carry")
	}
}
