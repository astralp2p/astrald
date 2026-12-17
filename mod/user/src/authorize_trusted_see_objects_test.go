package user

import (
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

var seeObjectsType = authapi.SeeObjectsAction{}.ObjectType()

func seeObjectsAction(actor *astral.Identity) *authapi.SeeObjectsAction {
	return &authapi.SeeObjectsAction{Action: authapi.NewAction(actor)}
}

// TestTrustedSeesObjectsOnThisNodeOnly pins the Trusted clause of SeeObjects,
// registered alone on the real auth walk. A ManageUserDataAction holder of
// this swarm reads objects as itself, also when it holds ManageSwarmAction
// too, as a claimed node does. A Member, a holder of ManageSwarmAction alone,
// an expelled or lapsed Trusted node, a Privileged node of another user's
// swarm and a stranger are refused. A see_objects contract that a Trusted or
// Privileged node signs gives its subject nothing, because the clause answers
// only for the caller.
//
// note: the walk's ban veto refuses the expelled node before the clause is
// asked, so the clause is also asked for it directly and must refuse it too.
func TestTrustedSeesObjectsOnThisNodeOnly(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(mod.trustedSeeObjectsAuthorizer())
	privileged, trusted, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	expelled, lapsed, outsider := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	swarmManager := astral.GenerateIdentity()
	seedMember(t, authority, userID, privileged, time.Hour, manageSwarmAction, manageUserDataAction)
	seedMember(t, authority, userID, swarmManager, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, trusted, time.Hour, manageUserDataAction)
	seedMember(t, authority, userID, member, time.Hour)
	seedMember(t, authority, userID, expelled, time.Hour, manageUserDataAction)
	seedMember(t, authority, userID, lapsed, -time.Minute, manageUserDataAction)
	seedMember(t, authority, astral.GenerateIdentity(), outsider, time.Hour, manageSwarmAction)
	seedBans(t, mod, sampleSigned(userID, expelled))
	if mod.AuthorizeTrustedSeeObjects(astral.NewContext(nil), seeObjectsAction(expelled)) {
		t.Fatal("the Trusted clause admits an expelled Trusted node")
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
		{"a holder of ManageSwarmAction alone", swarmManager, false},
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
	authority.Add(authmod.Func[*authapi.SeeObjectsAction](mod.AuthorizeTrustedSeeObjects))
	trusted, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, trusted, time.Hour, manageUserDataAction)
	indexPermit(t, authority, trusted, subject, seeObjectsType, 0)

	if !authority.Authorize(astral.NewContext(nil), seeObjectsAction(subject)) {
		t.Fatal("a see_objects contract from a Trusted node must carry when the clause is not NodeLocal")
	}
}
