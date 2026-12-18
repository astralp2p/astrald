package sys_test

import (
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/api/sys"
	sysclient "github.com/astralp2p/astral-go/api/sys/client"
	userapi "github.com/astralp2p/astral-go/api/user"
	userclient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// raiseAppRequest calls apphost.raise_app_request on node as client for a new
// subject, and returns the entry ID of the AppRequest it files.
func raiseAppRequest(ctx *astral.Context, client *astrald.Client, node *astral.Identity) (*astral.ObjectID, error) {
	args := query.Args{"subject": astral.GenerateIdentity().String(), "intent": "play"}
	ch, err := client.WithTarget(node).QueryChannel(ctx, "apphost.raise_app_request", args)
	if err != nil {
		return nil, err
	}
	defer ch.Close()

	var id *astral.ObjectID
	err = ch.Switch(channel.Expect(&id), channel.PassErrors, channel.WithContext(ctx))
	return id, err
}

// TestManagerAnswersAsTheNodeOrTheUser: on a claimed node that holds the user
// key, the appointed manager answers an app's AppRequest with
// user.answer_request: as the node, by default, the Approval is the node's;
// as the user, the Approval and the Decline are the user's. An identity no one
// appointed, an app here, is refused, and so is an as that names neither.
func TestManagerAnswersAsTheNodeOrTheUser(t *testing.T) {
	// why the switch: the test needs an app, and a node approves its own
	// registration with no answer only while the switch is on.
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_self_approve: true\n"})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	appointed, err := sysclient.New(n.Identity(), core.NewClientAs(n.Node, n.Identity())).
		RegisterManager(ctx, &sys.RegisterManagerRequest{Name: "manager"})
	if err != nil {
		t.Fatalf("sys.register_manager: %v", err)
	}
	userID := n.Bootstrap("").Identity
	asNode := core.NewClientAs(n.Node, n.Identity())
	app, err := registerApp(ctx, asNode, n.Identity())
	if err != nil {
		t.Fatalf("apphost.register on the claimed node: %v", err)
	}
	appAsApp := core.NewClientAs(n.Node, app.Identity)
	id, err := raiseAppRequest(ctx, appAsApp, n.Identity())
	if err != nil {
		t.Fatalf("apphost.raise_app_request as the app: %v", err)
	}

	asManager := userclient.New(n.Identity(), core.NewClientAs(n.Node, appointed.Identity))
	for _, c := range []struct {
		approve bool
		as      string
		issuer  *astral.Identity
	}{
		{true, "", n.Identity()},
		{true, "node", n.Identity()},
		{true, "user", userID},
		{false, "user", userID},
	} {
		answer, err := asManager.AnswerRequest(ctx, id, c.approve, c.as)
		if err != nil {
			t.Fatalf("user.answer_request approve=%v as %q as the manager: %v", c.approve, c.as, err)
		}
		switch a := answer.(type) {
		case *userapi.SignedApproval:
			if !c.approve || !a.Issuer.IsEqual(c.issuer) || !a.RequestID.IsEqual(id) {
				t.Errorf("approve=%v as %q answered the Approval %v by %v; want one by %v", c.approve, c.as, a.RequestID, a.Issuer, c.issuer)
			}
		case *userapi.SignedDecline:
			if c.approve || !a.Issuer.IsEqual(c.issuer) || !a.RequestID.IsEqual(id) {
				t.Errorf("approve=%v as %q answered the Decline %v by %v; want one by %v", c.approve, c.as, a.RequestID, a.Issuer, c.issuer)
			}
		default:
			t.Errorf("approve=%v as %q answered %v; want the manager's answer", c.approve, c.as, answer)
		}
	}

	_, err = asManager.AnswerRequest(ctx, id, true, "manager")
	if err == nil || !strings.Contains(err.Error(), usermod.ErrInvalidAs.Error()) {
		t.Errorf("user.answer_request as \"manager\": %v; want %q", err, usermod.ErrInvalidAs)
	}
	_, err = userclient.New(n.Identity(), appAsApp).AnswerRequest(ctx, id, true, "")
	requireNotPermitted(t, "user.answer_request as an app", err)
}
