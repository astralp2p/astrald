package sys_test

import (
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	apphostclient "github.com/astralp2p/astral-go/api/apphost/client"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/sys"
	sysclient "github.com/astralp2p/astral-go/api/sys/client"
	userclient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// registerApp calls apphost.register on node as client, with no nonce, and
// returns the access token it answers.
func registerApp(ctx *astral.Context, client *astrald.Client, node *astral.Identity) (*apphost.AccessToken, error) {
	ch, err := client.WithTarget(node).QueryChannel(ctx, apphost.MethodRegister, nil)
	if err != nil {
		return nil, err
	}
	defer ch.Close()

	if err = ch.Send(&apphost.RegisterRequest{Name: "app"}); err != nil {
		return nil, err
	}
	var token *apphost.AccessToken
	err = ch.Switch(channel.Expect(&token), channel.PassErrors, channel.WithContext(ctx))
	return token, err
}

// listAuthorizers calls auth.list_authorizers on node as client and returns
// the error it answers, or nil once it ends its list.
func listAuthorizers(ctx *astral.Context, client *astrald.Client, node *astral.Identity) error {
	ch, err := client.WithTarget(node).QueryChannel(ctx, authapi.MethodListAuthorizers, query.Args{})
	if err != nil {
		return err
	}
	defer ch.Close()

	return ch.Switch(channel.BreakOnEOS, channel.PassErrors, channel.WithContext(ctx),
		func(*authapi.AuthorizerAssignment) error { return nil })
}

// requireNotPermitted fails unless err is auth.ErrNotPermitted as an op
// answers it.
func requireNotPermitted(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), authapi.ErrNotPermitted.Error()) {
		t.Fatalf("%v: %v; want %q", what, err, authapi.ErrNotPermitted)
	}
}

// TestManagerMintsTheUserTokenOnItsClaimedNode: on a node wired as astrald
// wires it, the appointed manager claims the node with user.bootstrap and then
// administers its apps on its own: apphost.create_token for the user answers a
// token of the user, and apphost.list_tokens and auth.list_authorizers answer.
// An app that apphost.register minted is refused create_token, and so is the
// subject of a contract from the manager that names admin_manage_apps: the
// manager holds the action by appointment, which no contract extends (D134).
func TestManagerMintsTheUserTokenOnItsClaimedNode(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	appointed, err := sysclient.New(n.Identity(), core.NewClientAs(n.Node, n.Identity())).
		RegisterManager(ctx, &sys.RegisterManagerRequest{Name: "manager"})
	if err != nil {
		t.Fatalf("sys.register_manager: %v", err)
	}
	manager := core.NewClientAs(n.Node, appointed.Identity)
	claim, err := userclient.New(n.Identity(), manager).Bootstrap(ctx, "", "")
	if err != nil {
		t.Fatalf("user.bootstrap as the manager: %v", err)
	}

	apps := apphostclient.New(n.Identity(), manager)
	token, err := apps.CreateToken(ctx, claim.Identity, astral.Duration(time.Hour))
	if err != nil || !token.Identity.IsEqual(claim.Identity) {
		t.Fatalf("apphost.create_token for the user as the manager: %v, %v; want a token of %v", token, err, claim.Identity)
	}
	if _, err = apps.ListTokens(ctx, nil); err != nil {
		t.Fatalf("apphost.list_tokens as the manager: %v", err)
	}
	if err = listAuthorizers(ctx, manager, n.Identity()); err != nil {
		t.Fatalf("auth.list_authorizers as the manager: %v", err)
	}

	app, err := registerApp(ctx, core.NewClientAs(n.Node, n.Identity()), n.Identity())
	if err != nil {
		t.Fatalf("apphost.register on the claimed node: %v", err)
	}
	_, err = apphostclient.New(n.Identity(), core.NewClientAs(n.Node, app.Identity)).
		CreateToken(ctx, claim.Identity, astral.Duration(time.Hour))
	requireNotPermitted(t, "apphost.create_token as a registered app", err)

	authority := n.Modules().Find(authmod.ModuleName).(authmod.Module)
	extended := &authapi.SignedContract{Contract: &authapi.Contract{
		Issuer:    appointed.Identity,
		Subject:   app.Identity,
		Permits:   []*authapi.Permit{{Action: astral.String8(authapi.AdminManageAppsAction{}.ObjectType())}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}}
	if err = authority.SignContract(ctx, extended); err != nil {
		t.Fatalf("sign the manager's contract to the app: %v", err)
	}
	// why the index must hold it: the refusal is then the walk's, which never
	// asks the manager clause about a contract's issuer (authmod.NodeLocal).
	if err = authority.IndexContract(ctx, extended); err != nil {
		t.Fatalf("index the manager's contract to the app: %v", err)
	}
	_, err = apphostclient.New(n.Identity(), core.NewClientAs(n.Node, app.Identity)).
		CreateToken(ctx, claim.Identity, astral.Duration(time.Hour))
	requireNotPermitted(t, "apphost.create_token as the subject of the manager's contract", err)
}
