package apphost_test

import (
	"testing"

	apphostclient "github.com/astralp2p/astral-go/api/apphost/client"
	authapi "github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// requestContractOn calls apphost.request_contract on n as app through the
// astral-go client, and returns the entry ID of the request the call filed or
// re-attached to. The call leaves once it has the ID.
func requestContractOn(t *testing.T, n *nodetest.Node, app *astral.Identity, clauses []*authapi.Clause) *astral.ObjectID {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	var id *astral.ObjectID
	client := apphostclient.New(n.Identity(), core.NewClientAs(n.Node, app))
	_, err := client.RequestContract(ctx, clauses, func(obj astral.Object) {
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
// a call with the same clauses re-attaches to it.
func TestRequestContractFilesARequestTheSwarmAdmitsAcrossRestart(t *testing.T) {
	// why the switch: the test needs an app, and a node approves its own
	// registration with no answer only while the switch is on.
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_self_approve: true\n"})
	n.Bootstrap("")
	app := registerOn(t, n, "k7m2q5x9r3v4n8p1w6c0h2j5t9").Identity
	clauses := []*authapi.Clause{{Type: astral.String8(objectsapi.ReadObjectAction{}.ObjectType())}}

	first := requestContractOn(t, n, app, clauses)

	entry, ok := n.Modules().Find("user").(usermod.Module).SwarmGet(first)
	r, isRequest := entry.(*userapi.SignedContractRequest)
	if !ok || !isRequest || !r.FiledBy.IsEqual(n.Identity()) || !r.Identity.IsEqual(app) {
		t.Fatalf("SwarmState holds %v under the request ID; want a request %v filed for %v", entry, n.Identity(), app)
	}

	n.Restart()
	// why: the ban veto refuses the app until the user module has read the swarm state.
	<-n.Modules().Find("user").(usermod.Module).Ready()
	if second := requestContractOn(t, n, app, clauses); !second.IsEqual(first) {
		t.Fatalf("a call after a restart answered the request %v; want it to re-attach to %v", second, first)
	}
}

// TestUserApprovesHostsOwnRequestAsTheUser: in a one-node world, an app asks
// its host, the claimed node, for object reads and searches. The user's
// user.answer_request as the user on the host writes the host link, from the
// user to the host, which the host proposed and both signed, and the host
// links its app: the call ends with the link from the host to the app, which
// names the request, carries each clause undelegable and verifies, and the
// app holds each clause it was refused before. A second call for the same
// clauses answers the same link and files nothing.
//
// why as the user: the host is the only Privileged node, and it may not
// approve the request it filed as itself.
func TestUserApprovesHostsOwnRequestAsTheUser(t *testing.T) {
	// why the switch: the test needs an app, and a node approves its own
	// registration with no answer only while the switch is on.
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_self_approve: true\n"})
	userID := n.Bootstrap("").Identity
	app := registerOn(t, n, "h3n8v2c6p4w9z1k7m5q2r8t0x3").Identity
	clauses := []*authapi.Clause{
		{Type: astral.String8(objectsapi.ReadObjectAction{}.ObjectType())},
		{Type: astral.String8(objectsapi.SearchObjectAction{}.ObjectType())},
	}
	authority := n.Modules().Find(authmod.ModuleName).(authmod.Module)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	actions := []authapi.Authorizable{
		&objectsapi.ReadObjectAction{Check: authapi.NewCheck(app), ObjectID: &astral.ObjectID{Size: 1}},
		&objectsapi.SearchObjectAction{Check: authapi.NewCheck(app), ObjectID: &astral.ObjectID{Size: 1}},
	}
	for _, a := range actions {
		if authority.Authorize(ctx, a) {
			t.Fatalf("the app holds %v before it asks; want refused", a.ObjectType())
		}
	}

	link, id := requestApprovedContract(t, ctx, n, app, userID, clauses)

	if !link.Issuer.IsEqual(n.Identity()) || !link.Subject.IsEqual(app) || !link.RequestID.IsEqual(id) {
		t.Fatalf("answered %v → %v for %v; want %v → %v for %v", link.Issuer, link.Subject, link.RequestID, n.Identity(), app, id)
	}
	if len(link.Clauses) != len(clauses) || link.Clauses[0].Delegation != 0 || link.Clauses[1].Delegation != 0 {
		t.Fatalf("the link carries %v; want %v undelegable", link.Clauses, clauses)
	}
	if err := authority.VerifyContract(link); err != nil {
		t.Fatalf("the link does not verify: %v", err)
	}
	for _, a := range actions {
		if !authority.Authorize(ctx, a) {
			t.Errorf("the app is refused %v through the link; want allowed", a.ObjectType())
		}
	}
	p := proposalFor(t, ctx, n, id)
	if p == nil || !p.ProposedBy.IsEqual(n.Identity()) || !p.Contract.Issuer.IsEqual(userID) || !p.Contract.Subject.IsEqual(n.Identity()) || p.Contract.Clauses[0].Delegation != 1 {
		t.Fatalf("the set holds the proposal %v; want the host's of the link from the user %v to the host, delegable one hop", p, userID)
	}

	again, err := apphostclient.New(n.Identity(), core.NewClientAs(n.Node, app)).RequestContract(ctx, clauses, func(obj astral.Object) {
		t.Errorf("a second call sent %v; want the link alone", obj)
	})
	if err != nil {
		t.Fatalf("a second call answered %v; want the link", err)
	}
	linkID, err := astral.ResolveObjectID(link)
	if err != nil {
		t.Fatalf("resolve the ID of the link: %v", err)
	}
	againID, err := astral.ResolveObjectID(again)
	if err != nil {
		t.Fatalf("resolve the ID of the second answer: %v", err)
	}
	if !againID.IsEqual(linkID) {
		t.Fatalf("a second call answered %v; want the same link %v", again, link)
	}
}

// requestApprovedContract calls apphost.request_contract on n as app for
// clauses, has userID approve the request through user.answer_request on n
// once the call sends its entry ID, and returns the contract and the ID.
//
// why a refused approval ends the call: the request would wait for an answer
// until the test's timeout.
func requestApprovedContract(t *testing.T, ctx *astral.Context, n *nodetest.Node, app, userID *astral.Identity, clauses []*authapi.Clause) (*authapi.SignedContract, *astral.ObjectID) {
	t.Helper()
	callCtx, stop := ctx.WithCancel()
	defer stop()
	var id *astral.ObjectID
	answered := make(chan error, 1)
	client := apphostclient.New(n.Identity(), core.NewClientAs(n.Node, app))
	link, err := client.RequestContract(callCtx, clauses, func(obj astral.Object) {
		got, ok := obj.(*astral.ObjectID)
		if !ok || id != nil {
			return
		}
		id = got
		go func() {
			_, err := n.User(userID).AnswerRequest(ctx, got, true, "user")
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
func proposalFor(t *testing.T, ctx *astral.Context, n *nodetest.Node, id *astral.ObjectID) (found *userapi.SignedContractProposal) {
	t.Helper()
	err := n.Modules().Find(usermod.ModuleName).(usermod.Module).SwarmEach(ctx, func(_ *astral.ObjectID, obj astral.Object) bool {
		p, ok := obj.(*userapi.SignedContractProposal)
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
