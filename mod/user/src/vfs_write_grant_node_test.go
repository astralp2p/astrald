package user_test

import (
	"strings"
	"testing"
	"time"

	apphostclient "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
)

// TestUserGrantsAnAppAWriteOfAnotherAppsVFS: an app of Member host b asks with
// apphost.request_contract for a write of the VFS "shared" of another app.
// Manager node a refuses to approve it as itself, and the user approves it
// there. The app then writes that VFS and no other, and cannot pass the write
// on.
func TestUserGrantsAnAppAWriteOfAnotherAppsVFS(t *testing.T) {
	a, b := runJoinedPair(t)
	ctx, cancel := netContext()
	defer cancel()
	owner, app, third := provisionApp(t, b), provisionApp(t, b), provisionApp(t, b)
	write := func(caller, vfsID *astral.Identity, name string) error {
		return writeNamed(ctx, clientOn(b, b, caller), vfsID, name, []byte(caller.String()))
	}
	refused := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), vfs.ErrNotPermitted.Error()) {
			t.Errorf("%s: %v; want %v", what, err, vfs.ErrNotPermitted)
		}
	}
	for _, own := range []struct {
		id   *astral.Identity
		name string
	}{{owner, "shared"}, {owner, "default"}, {third, "default"}} {
		if err := write(own.id, own.id, own.name); err != nil {
			t.Fatalf("an app writes its own VFS %q: %v", own.name, err)
		}
	}
	clause := clauseOf(vfs.WriteAction{}.ObjectType(), &vfs.Ref{VFS: owner, Name: "shared"})

	lendWrite(t, b, b.Identity(), app, clause)
	refused("the app writes the VFS by a contract of its host alone", write(app, owner, "shared"))

	requestAsUser(t, b, a, app, clause)
	if err := write(app, owner, "shared"); err != nil {
		t.Fatalf("the app writes the VFS the user granted: %v", err)
	}
	refused("the app writes another VFS of the owner", write(app, owner, "default"))
	refused("the app writes a VFS of a third app", write(app, third, "default"))
	refused("the app writes the VFS of the node", write(app, b.Identity(), "default"))

	lendWrite(t, b, app, third, clause)
	refused("a third app writes the VFS by a contract of the app", write(third, owner, "shared"))
}

// lendWrite signs on n a contract with clause from issuer to subject, and
// indexes it there.
func lendWrite(t *testing.T, n *nodetest.Node, issuer, subject *astral.Identity, clause *auth.Clause) {
	t.Helper()
	ctx := astral.NewContext(nil)
	sc := &auth.SignedContract{Contract: &auth.Contract{
		Issuer:    issuer,
		Subject:   subject,
		Clauses:   []*auth.Clause{clause},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}}
	if err := authOf(n).SignContract(ctx, sc); err != nil {
		t.Fatalf("sign the contract: %v", err)
	}
	if err := authOf(n).IndexContract(ctx, sc); err != nil {
		t.Fatalf("index the contract: %v", err)
	}
}

// requestAsUser has app ask host for clause and, once keyNode holds the
// request, checks that keyNode may not approve it as itself and approves it
// there as the user. It returns once the call answered the app's contract.
func requestAsUser(t *testing.T, host, keyNode *nodetest.Node, app *astral.Identity, clause *auth.Clause) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	answered := false
	answer := func(obj astral.Object) {
		id, ok := obj.(*astral.ObjectID)
		if !ok || answered {
			return
		}
		answered = true
		nodetest.WaitFor(t, "the key node holds the request", func() bool { return swarmStoreOf(t, keyNode).Has(id) })
		client := keyNode.User(activeContractOf(keyNode).Issuer)
		if _, err := client.AnswerRequest(ctx, id, true, "node"); err == nil || !strings.Contains(err.Error(), "no power") {
			t.Errorf("the approval as the manager node: %v; want no power", err)
		}
		if _, err := client.AnswerRequest(ctx, id, true, "user"); err != nil {
			t.Errorf("the approval as the user: %v", err)
		}
	}
	client := apphostclient.New(host.Identity(), core.NewClientAs(host.Node, app))
	link, err := client.RequestContract(ctx, []*auth.Clause{clause}, answer)
	if err != nil {
		t.Fatalf("apphost.request_contract: %v", err)
	}
	if !link.Issuer.IsEqual(host.Identity()) || !link.Subject.IsEqual(app) {
		t.Fatalf("apphost.request_contract answered %v; want a contract from the host to the app", link)
	}
}
