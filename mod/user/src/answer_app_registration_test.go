package user

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// actorAuth allows the actions of allowed and refuses every other actor.
type actorAuth struct {
	authmod.Module
	allowed *astral.Identity
}

func (a actorAuth) Authorize(_ *astral.Context, action auth.ActionObject) bool {
	return action.Actor().IsEqual(a.allowed)
}

// registrationRequest returns a stored app registration request, open for an
// hour.
func registrationRequest() *user.SignedApphostRegisterIdentityRequest {
	now := astral.Now()
	return &user.SignedApphostRegisterIdentityRequest{ApphostRegisterIdentityRequest: &user.ApphostRegisterIdentityRequest{
		FiledBy: astral.GenerateIdentity(), Name: "app", FiledAt: now, Timeout: user.RequestDeadline(now),
	}, FiledBySig: validSig()}
}

// TestApproveAppRegistrationWritesNodeApprovalOnce: an approval of an app
// registration asks auth for ApproveAppRegistrationAction with the caller as
// actor, then with the node, the Approval's issuer, and writes and answers an
// Approval of the request that the node key signs. A second approval answers
// the same Approval and writes nothing.
func TestApproveAppRegistrationWritesNodeApprovalOnce(t *testing.T) {
	req := registrationRequest()
	f := newAnswerFixture(t, true, req)
	id, caller := mustID(t, req), astral.GenerateIdentity()

	first := f.answer(t, caller, id, "approve", "")
	after := SwarmIDsForTest(f.mod.swarmState)
	second := f.answer(t, caller, id, "approve", "")

	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("answered %v, then %v; want one approval each", first, second)
	}
	a, ok := first[0].(*user.SignedApproval)
	if !ok || a.IsNil() || !a.Issuer.IsEqual(f.nodeID) || !a.RequestID.IsEqual(id) {
		t.Fatalf("answered %v; want an Approval of %v by the node %v", first[0], id, f.nodeID)
	}
	if err := secp256k1mod.VerifyASN1(secp256k1.PublicKey(f.key), a.SignableHash(), a.IssuerSig); err != nil {
		t.Fatalf("the node key did not sign the approval: %v", err)
	}
	requireEntry(t, second[0], mustID(t, a))
	if len(after) != 2 {
		t.Fatalf("the set holds %v; want the request and one approval", after)
	}
	f.requireUnchanged(t, after)

	actions := f.auth.recorded()
	if len(actions) != 4 {
		t.Fatalf("asked auth for %v; want the caller's action, then the node's, per approval", actions)
	}
	for i, action := range actions {
		actor := []*astral.Identity{caller, f.nodeID}[i%2]
		got, ok := action.(*user.ApproveAppRegistrationAction)
		if !ok || !got.Actor().IsEqual(actor) || !got.RequestID.IsEqual(id) {
			t.Fatalf("asked auth for %v; want %v of %v for %v", action, user.ApproveAppRegistrationAction{}.ObjectType(), id, actor)
		}
	}
}

// TestApproveAppRegistrationWithoutNodePowerReportsNoPower: when auth allows
// the caller, such as the user, but not the node, an approval of an app
// registration answers "no power" and writes nothing, since the node would
// issue an Approval that carries no power when it is read.
func TestApproveAppRegistrationWithoutNodePowerReportsNoPower(t *testing.T) {
	req := registrationRequest()
	f := newAnswerFixture(t, true, req)
	before := SwarmIDsForTest(f.mod.swarmState)
	caller := astral.GenerateIdentity()
	f.mod.Auth = actorAuth{allowed: caller}

	objs := f.answer(t, caller, mustID(t, req), "approve", "")

	requireRefusal(t, objs, usermod.ErrNoPower.Error())
	f.requireUnchanged(t, before)
}
