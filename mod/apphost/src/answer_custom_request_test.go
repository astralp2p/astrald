package apphost

import (
	"errors"
	"testing"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/astral"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// customRequestAnswer returns the answer kind of an app request that mod
// provides.
func customRequestAnswer(t *testing.T, mod *Module) usermod.AnswerKind {
	t.Helper()
	kind, ok := mod.AnswerKinds()[apphostapi.SignedCustomRequest{}.ObjectType()]
	if !ok {
		t.Fatal("no answer kind for an app request")
	}
	return kind
}

// appRequestHost returns the module of node self whose auth runs the two
// clauses of ApproveCustomRequestAction over u, the user module.
func appRequestHost(self *astral.Identity, u *appRequestUser) (*Module, *clauseAuth) {
	authority := &clauseAuth{}
	mod := &Module{Deps: Deps{Auth: authority}, node: &serveAppsNode{id: self}, OptionalDeps: OptionalDeps{User: u}}
	authority.clauses = []authmod.TypedHandler{mod.approveCustomRequestAuthorizer(), mod.holderApproveCustomRequestAuthorizer()}
	return mod, authority
}

// TestCustomRequestApproveNeedsHostedApp: an approval of an app request
// answers "the app is not hosted by the filer", asks auth nothing and asks for
// no Approval while SwarmState holds no hosted_app contract from the filer to
// the app: none at all, one to another app, one from another node, or a
// contract of another shape. With the filer's hosted_app contract it answers
// the Approval. The answer action is ApproveCustomRequestAction of the request
// for the caller.
func TestCustomRequestApproveNeedsHostedApp(t *testing.T) {
	self, app, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	req := customRequestFiledBy(self, app, apphostapi.ApproverManageSwarm)
	id := entryID(t, req)

	wide := hostedAppContract(self, app)
	wide.Permits[0].Delegation = 1
	for _, c := range []struct {
		name    string
		entries []astral.Object
	}{
		{"no hosted_app contract", nil},
		{"one to another app", []astral.Object{hostedAppContract(self, other)}},
		{"one from another node", []astral.Object{hostedAppContract(other, app)}},
		{"one with delegation", []astral.Object{wide}},
	} {
		u := newAppRequestUser(t, self, append([]astral.Object{req}, c.entries...)...)
		u.powers[self.String()] = []string{manageSwarmAction}
		mod, authority := appRequestHost(self, u)

		objs, err := customRequestAnswer(t, mod).Approve(astral.NewContext(nil), usermod.AnswerAsNode, id, req)
		if !errors.Is(err, apphostmod.ErrAppNotHosted) || len(objs) != 0 {
			t.Errorf("%s: Approve = %v, %v; want %v", c.name, objs, err, apphostmod.ErrAppNotHosted)
		}
		if len(authority.asked) != 0 || len(u.signers) != 0 {
			t.Errorf("%s: asked auth %v and for Approvals by %v; want nothing", c.name, authority.asked, u.signers)
		}
	}

	u := newAppRequestUser(t, self, req, hostedAppContract(self, app))
	u.powers[self.String()] = []string{manageSwarmAction}
	mod, _ := appRequestHost(self, u)
	kind := customRequestAnswer(t, mod)
	objs, err := kind.Approve(astral.NewContext(nil), usermod.AnswerAsNode, id, req)
	if err != nil || len(objs) != 1 {
		t.Fatalf("Approve with the filer's hosted_app contract = %v, %v; want the node's Approval", objs, err)
	}

	caller := astral.GenerateIdentity()
	action, ok := kind.Action(caller, id).(*apphostapi.ApproveCustomRequestAction)
	if !ok || !action.Actor().IsEqual(caller) || !action.RequestID.IsEqual(id) {
		t.Fatalf("answer action %v; want %v of %v for the caller", action, apphostapi.ApproveCustomRequestAction{}.ObjectType(), id)
	}
}

// TestApproveCustomRequestAsNodeWithoutManageSwarmHasNoPower: on a node that
// holds no ManageSwarmAction, the node key's approval of a request of level
// manage_swarm answers "no power" and asks for no Approval. A holder approves
// it with the node key, and the user key approves it on any node. The node
// key's approval of a request of level user answers "no power" even on a
// holder.
func TestApproveCustomRequestAsNodeWithoutManageSwarmHasNoPower(t *testing.T) {
	self, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	swarmLevel := customRequestFiledBy(self, app, apphostapi.ApproverManageSwarm)
	userLevel := customRequestFiledBy(self, app, apphostapi.ApproverUser)
	hosted := hostedAppContract(self, app)

	for _, c := range []struct {
		name   string
		holder bool
		req    *apphostapi.SignedCustomRequest
		as     usermod.AnswerSigner
		want   error
	}{
		{"node key, plain member, manage_swarm", false, swarmLevel, usermod.AnswerAsNode, usermod.ErrNoPower},
		{"node key, holder, manage_swarm", true, swarmLevel, usermod.AnswerAsNode, nil},
		{"user key, plain member, manage_swarm", false, swarmLevel, usermod.AnswerAsUser, nil},
		{"node key, holder, user", true, userLevel, usermod.AnswerAsNode, usermod.ErrNoPower},
		{"user key, plain member, user", false, userLevel, usermod.AnswerAsUser, nil},
	} {
		u := newAppRequestUser(t, self, c.req, hosted)
		if c.holder {
			u.powers[self.String()] = []string{manageSwarmAction}
		}
		mod, authority := appRequestHost(self, u)
		id := entryID(t, c.req)

		objs, err := customRequestAnswer(t, mod).Approve(astral.NewContext(nil), c.as, id, c.req)
		if c.want != nil {
			if !errors.Is(err, c.want) || len(objs) != 0 || len(u.signers) != 0 {
				t.Errorf("%s: Approve = %v, %v after Approvals by %v; want %v and none", c.name, objs, err, u.signers, c.want)
			}
			continue
		}
		if err != nil || len(objs) != 1 || len(u.signers) != 1 || u.signers[0] != c.as {
			t.Errorf("%s: Approve = %v, %v after Approvals by %v; want one by %q", c.name, objs, err, u.signers, c.as)
			continue
		}
		signer := self
		if c.as == usermod.AnswerAsUser {
			signer = u.owner
		}
		asked, ok := authority.asked[0].(*apphostapi.ApproveCustomRequestAction)
		if len(authority.asked) != 1 || !ok || !asked.Actor().IsEqual(signer) || !asked.RequestID.IsEqual(id) {
			t.Errorf("%s: asked auth for %v; want the action of the signer %v", c.name, authority.asked, signer)
		}
	}
}
