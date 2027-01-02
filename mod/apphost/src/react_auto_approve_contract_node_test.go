package apphost_test

import (
	"testing"

	apphostclient "github.com/astralp2p/astral-go/api/apphost/client"
	authapi "github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/secp256k1"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

const autoApproveBoth = "register_auto_approve: true\ncontract_auto_approve: true\n"

// requestWithNoAnswer calls apphost.request_contract on n as app for clauses,
// with nobody calling user.answer_request, and returns the link and the entry
// ID of the request the call filed.
func requestWithNoAnswer(t *testing.T, n *nodetest.Node, app *astral.Identity, clauses []*authapi.Clause) (*authapi.SignedContract, *astral.ObjectID) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	var id *astral.ObjectID
	link, err := apphostclient.New(n.Identity(), core.NewClientAs(n.Node, app)).RequestContract(ctx, clauses, func(obj astral.Object) {
		if got, ok := obj.(*astral.ObjectID); ok && id == nil {
			id = got
		}
	})
	if err != nil || id == nil {
		t.Fatalf("apphost.request_contract answered %v, %v for the request %v; want a filed request and its link", link, err, id)
	}
	if !link.Issuer.IsEqual(n.Identity()) || !link.Subject.IsEqual(app) || !link.RequestID.IsEqual(id) {
		t.Fatalf("answered %v → %v for %v; want %v → %v for %v", link.Issuer, link.Subject, link.RequestID, n.Identity(), app, id)
	}
	return link, id
}

// requireHostLinkBy fails unless n holds the proposal of a link from issuer to
// host for the request id.
func requireHostLinkBy(t *testing.T, n *nodetest.Node, id *astral.ObjectID, issuer, host *astral.Identity) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	p := proposalFor(t, ctx, n, id)
	if p == nil || !p.Contract.Issuer.IsEqual(issuer) || !p.Contract.Subject.IsEqual(host) {
		t.Fatalf("the set holds the proposal %v; want a link from %v to %v", p, issuer, host)
	}
}

// TestContractAutoApproveOnOneNode: in a one-node world with
// contract_auto_approve on, the request of an app is answered with no
// user.answer_request. The user issues the host link, since the host may not
// approve its own request, and the app holds the action it asked for.
func TestContractAutoApproveOnOneNode(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": autoApproveBoth})
	userID := n.Bootstrap("").Identity
	app := registerOn(t, n, "p4t8w2k6n0r3x7c1v5m9q2h8j4").Identity
	read := objectsapi.ReadObjectAction{}.ObjectType()

	_, id := requestWithNoAnswer(t, n, app, []*authapi.Clause{{Type: astral.String8(read)}})

	requireHostLinkBy(t, n, id, userID, n.Identity())
	authority := n.Modules().Find(authmod.ModuleName).(authmod.Module)
	if !authority.Authorize(astral.NewContext(nil), &objectsapi.ReadObjectAction{Check: authapi.NewCheck(app), ObjectID: &astral.ObjectID{Size: 1}}) {
		t.Fatal("the app is refused the read; want allowed")
	}
}

// TestContractAutoApproveAnswersAMemberHost: node a, with
// contract_auto_approve on, stores the user's key. It answers the requests
// that Member host b files for its app, once they reach it: a read as itself,
// and a VFS write, which only the user approves, as the user. The switch of b
// is off.
func TestContractAutoApproveAnswersAMemberHost(t *testing.T) {
	key := secp256k1.New()
	userID := secp256k1.Identity(secp256k1.PublicKey(key))
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "contract_auto_approve: true\n"})
	claimWithKey(t, a, key)
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_auto_approve: true\n"})
	join(t, b, a, key)
	app := registerOn(t, b, "z6y1f5s9d3g7l2b8n4u0e6i1o5").Identity

	_, read := requestWithNoAnswer(t, b, app, []*authapi.Clause{{Type: astral.String8(objectsapi.ReadObjectAction{}.ObjectType())}})
	requireHostLinkBy(t, b, read, a.Identity(), b.Identity())

	write := &authapi.Clause{Type: astral.String8(vfsapi.WriteAction{}.ObjectType()), Constraints: astral.NewBundle()}
	if err := write.Constraints.Append(a.Identity()); err != nil {
		t.Fatal(err)
	}
	link, id := requestWithNoAnswer(t, b, app, []*authapi.Clause{write})
	requireHostLinkBy(t, b, id, userID, b.Identity())

	// why: a sync still running when the test ends can reach the nodes of the
	// next test (see the fixme in core/nodetest); the link is the last entry.
	linkID, err := astral.ResolveObjectID(link)
	if err != nil {
		t.Fatalf("resolve the ID of the link: %v", err)
	}
	nodetest.WaitFor(t, "a holds the app link", func() bool {
		_, ok := userOf(a).SwarmGet(linkID)
		return ok
	})
}
