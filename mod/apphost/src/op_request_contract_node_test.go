package apphost_test

import (
	"testing"

	apphostclient "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// requestContractOn calls apphost.request_contract on n as app through the
// astral-go client, and returns the entry ID of the request the call filed or
// re-attached to. The call leaves once it has the ID.
func requestContractOn(t *testing.T, n *nodetest.Node, app *astral.Identity, permits []*auth.Permit) *astral.ObjectID {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	var id *astral.ObjectID
	client := apphostclient.New(n.Identity(), core.NewClientAs(n.Node, app))
	_, err := client.RequestContract(ctx, permits, func(obj astral.Object) {
		if got, ok := obj.(*astral.ObjectID); ok && id == nil {
			id = got
			cancel()
		}
	})
	if id == nil {
		t.Fatalf("apphost.request_contract on %v answered no request ID: %v", n.Identity(), err)
	}
	return id
}

// TestRequestContractFilesARequestTheSwarmAdmitsAcrossRestart: an app that
// the node registered calls apphost.request_contract. The node files a
// ContractRequest for the app that its SwarmState admits, and after a restart
// a call with the same permits re-attaches to it.
func TestRequestContractFilesARequestTheSwarmAdmitsAcrossRestart(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	n.Bootstrap("")
	app := registerOn(t, n, "k7m2q5x9").Identity
	permits := []*auth.Permit{{Action: "mod.auth.see_objects_action"}}

	first := requestContractOn(t, n, app, permits)

	entry, ok := n.Modules().Find("user").(usermod.Module).SwarmGet(first)
	r, isRequest := entry.(*user.SignedContractRequest)
	if !ok || !isRequest || !r.FiledBy.IsEqual(n.Identity()) || !r.Identity.IsEqual(app) {
		t.Fatalf("SwarmState holds %v under the request ID; want a request %v filed for %v", entry, n.Identity(), app)
	}

	n.Restart()
	if second := requestContractOn(t, n, app, permits); !second.IsEqual(first) {
		t.Fatalf("a call after a restart answered the request %v; want it to re-attach to %v", second, first)
	}
}

// TestUserApprovesPrivilegedHostsOwnRequestWithAppLink: in a one-node world,
// an app asks its host, the claimed node, for SeeObjects and ServeObjects.
// The user's user.answer_request on the host ends the call with the link from
// the host to the app: it names the request, carries each permit undelegable
// and verifies, and the app holds each permit it was refused before. The
// host wrote no proposal for the request, so its reactor did not answer it.
// A second call for the same permits answers the same link and files
// nothing.
//
// why: the host is the only Privileged node, so no other node may approve the
// request it filed.
func TestUserApprovesPrivilegedHostsOwnRequestWithAppLink(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	userID := n.Bootstrap("").Identity
	app := registerOn(t, n, "h3n8v2c6").Identity
	permits := []*auth.Permit{
		{Action: astral.String8(auth.SeeObjectsAction{}.ObjectType())},
		{Action: astral.String8(auth.ServeObjectsAction{}.ObjectType())},
	}
	authority := n.Modules().Find(authmod.ModuleName).(authmod.Module)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	actions := []auth.ActionObject{
		&auth.SeeObjectsAction{Action: auth.NewAction(app)},
		&auth.ServeObjectsAction{Action: auth.NewAction(app), Role: auth.RoleDescriber},
	}
	for _, a := range actions {
		if authority.Authorize(ctx, a) {
			t.Fatalf("the app holds %v before it asks; want refused", a.ObjectType())
		}
	}

	link, id := requestApprovedContract(t, ctx, n, app, userID, permits)

	if !link.Issuer.IsEqual(n.Identity()) || !link.Subject.IsEqual(app) || !link.RequestID.IsEqual(id) {
		t.Fatalf("answered %v → %v for %v; want %v → %v for %v", link.Issuer, link.Subject, link.RequestID, n.Identity(), app, id)
	}
	if len(link.Permits) != len(permits) || link.Permits[0].Delegation != 0 || link.Permits[1].Delegation != 0 {
		t.Fatalf("the link carries %v; want %v undelegable", link.Permits, permits)
	}
	if err := authority.VerifyContract(link); err != nil {
		t.Fatalf("the link does not verify: %v", err)
	}
	for _, a := range actions {
		if !authority.Authorize(ctx, a) {
			t.Errorf("the app is refused %v through the link; want allowed", a.ObjectType())
		}
	}
	if p := proposalFor(t, ctx, n, id); p != nil {
		t.Fatalf("the host proposed %v for its own request; want no reactor answer", p.Contract)
	}

	again, err := apphostclient.New(n.Identity(), core.NewClientAs(n.Node, app)).RequestContract(ctx, permits, func(obj astral.Object) {
		t.Errorf("a second call sent %v; want the link alone", obj)
	})
	if err != nil {
		t.Fatalf("a second call answered %v; want the link", err)
	}
	if !resolveID(t, again).IsEqual(resolveID(t, link)) {
		t.Fatalf("a second call answered %v; want the same link %v", again, link)
	}
}

// requestApprovedContract calls apphost.request_contract on n as app for
// permits, has userID approve the request through user.answer_request on n
// once the call sends its entry ID, and returns the contract and the ID.
//
// why a refused approval ends the call: the request would wait for an answer
// until the test's timeout.
func requestApprovedContract(t *testing.T, ctx *astral.Context, n *nodetest.Node, app, userID *astral.Identity, permits []*auth.Permit) (*auth.SignedContract, *astral.ObjectID) {
	t.Helper()
	callCtx, stop := ctx.WithCancel()
	defer stop()
	var id *astral.ObjectID
	answered := make(chan error, 1)
	client := apphostclient.New(n.Identity(), core.NewClientAs(n.Node, app))
	link, err := client.RequestContract(callCtx, permits, func(obj astral.Object) {
		got, ok := obj.(*astral.ObjectID)
		if !ok || id != nil {
			return
		}
		id = got
		go func() {
			_, err := n.User(userID).AnswerRequest(ctx, got, true)
			if err != nil {
				stop()
			}
			answered <- err
		}()
	})
	if id == nil {
		t.Fatalf("apphost.request_contract answered %v, %v and no request ID; want the request", link, err)
	}
	if err := <-answered; err != nil {
		t.Fatalf("the user's approval of %v: %v", id, err)
	}
	if err != nil {
		t.Fatalf("apphost.request_contract answered %v; want the link", err)
	}
	return link, id
}

// proposalFor returns a proposal of a contract for the request id that n
// holds, or nil.
func proposalFor(t *testing.T, ctx *astral.Context, n *nodetest.Node, id *astral.ObjectID) (found *user.SignedContractProposal) {
	t.Helper()
	err := n.Modules().Find(usermod.ModuleName).(usermod.Module).SwarmEach(ctx, func(_ *astral.ObjectID, obj astral.Object) bool {
		p, ok := obj.(*user.SignedContractProposal)
		if ok && !p.IsNil() && p.Contract != nil && p.Contract.RequestID != nil && p.Contract.RequestID.IsEqual(id) {
			found = p
		}
		return found == nil
	})
	if err != nil {
		t.Fatalf("list the set of %v: %v", n.Identity(), err)
	}
	return found
}

// resolveID returns the object ID of obj.
func resolveID(t *testing.T, obj astral.Object) *astral.ObjectID {
	t.Helper()
	id, err := astral.ResolveObjectID(obj)
	if err != nil {
		t.Fatalf("resolve the ID of %v: %v", obj.ObjectType(), err)
	}
	return id
}
