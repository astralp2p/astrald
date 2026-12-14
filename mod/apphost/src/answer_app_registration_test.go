package apphost

import (
	"errors"
	"testing"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// approvalUser is the user module of a node whose Approval of every request is
// approval. It counts the calls of NodeApproval.
type approvalUser struct {
	usermod.Module
	approval *user.SignedApproval
	calls    int
}

func (u *approvalUser) NodeApproval(*astral.Context, *astral.ObjectID) (*user.SignedApproval, error) {
	u.calls++
	return u.approval, nil
}

// approvingHost returns the module of node self whose auth answers verdict,
// and the user module that holds the node's Approval of the request id.
func approvingHost(self *astral.Identity, id *astral.ObjectID, verdict bool) (*Module, *recordingAuth, *approvalUser) {
	u := &approvalUser{approval: &user.SignedApproval{Approval: user.NewApproval(self, id)}}
	authority := &recordingAuth{verdict: verdict}
	mod := &Module{Deps: Deps{Auth: authority}, node: &serveAppsNode{id: self}, OptionalDeps: OptionalDeps{User: u}}
	return mod, authority, u
}

// registrationAnswer returns the answer kind of a registration request that
// mod provides.
func registrationAnswer(t *testing.T, mod *Module) usermod.AnswerKind {
	t.Helper()
	kind, ok := mod.AnswerKinds()[apphostapi.SignedRegisterIdentityRequest{}.ObjectType()]
	if !ok {
		t.Fatal("no answer kind for a registration request")
	}
	return kind
}

// TestApproveAppRegistrationReturnsNodeApproval: the answer action of a
// registration is ApproveAppRegistrationAction of the request for the caller.
// An approval asks auth for that action with this node as actor, then answers
// this node's Approval, which the user module finds or signs.
func TestApproveAppRegistrationReturnsNodeApproval(t *testing.T) {
	self, caller := astral.GenerateIdentity(), astral.GenerateIdentity()
	id := entryID(t, registrationFiledBy(self))
	mod, authority, u := approvingHost(self, id, true)
	kind := registrationAnswer(t, mod)

	action, ok := kind.Action(caller, id).(*apphostapi.ApproveAppRegistrationAction)
	if !ok || !action.Actor().IsEqual(caller) || !action.RequestID.IsEqual(id) {
		t.Fatalf("answer action %v; want %v of %v for the caller", action, apphostapi.ApproveAppRegistrationAction{}.ObjectType(), id)
	}

	objs, err := kind.Approve(astral.NewContext(nil), id, registrationFiledBy(self))
	if err != nil || len(objs) != 1 || objs[0] != u.approval {
		t.Fatalf("Approve = %v, %v; want the node's Approval", objs, err)
	}
	if len(authority.actions) != 1 {
		t.Fatalf("asked auth for %v; want the node's action", authority.actions)
	}
	asked, ok := authority.actions[0].(*apphostapi.ApproveAppRegistrationAction)
	if !ok || !asked.Actor().IsEqual(self) || !asked.RequestID.IsEqual(id) {
		t.Fatalf("asked auth for %v; want %v of %v for the node", authority.actions[0], apphostapi.ApproveAppRegistrationAction{}.ObjectType(), id)
	}
}

// TestApproveAppRegistrationWithoutNodePowerReportsNoPower: when auth refuses
// this node, an approval of a registration answers "no power" and asks for no
// Approval, since this node would issue an Approval that carries no power
// when it is read.
func TestApproveAppRegistrationWithoutNodePowerReportsNoPower(t *testing.T) {
	self := astral.GenerateIdentity()
	id := entryID(t, registrationFiledBy(self))
	mod, _, u := approvingHost(self, id, false)

	objs, err := registrationAnswer(t, mod).Approve(astral.NewContext(nil), id, nil)
	if !errors.Is(err, usermod.ErrNoPower) || len(objs) != 0 {
		t.Fatalf("Approve = %v, %v; want %v", objs, err, usermod.ErrNoPower)
	}
	if u.calls != 0 {
		t.Errorf("asked the user module for an Approval %d times; want none", u.calls)
	}
}
