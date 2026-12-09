package apphost_test

import (
	"testing"

	apphostclient "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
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
