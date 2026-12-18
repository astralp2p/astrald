package apphost_test

import (
	"strings"
	"testing"

	apphostclient "github.com/astralp2p/astral-go/api/apphost/client"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/indexing"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	objectsclient "github.com/astralp2p/astral-go/api/objects/client"
	"github.com/astralp2p/astral-go/api/services"
	servicesclient "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	"github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// TestHostedAppServesOnABootedNode: on a node wired as astrald wires it, an app whose hosting contract carries no
// other clause registers a handler, advertises a service and registers blueprints. The node identity is refused
// the handler and the service, and an identity with no hosting contract is refused all three.
func TestHostedAppServesOnABootedNode(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	token, err := n.Modules().Find(apphost.ModuleName).(apphost.Module).ProvisionApp(ctx, nil)
	if err != nil {
		t.Fatalf("provision an app: %v", err)
	}
	app, stranger := token.Identity, astral.GenerateIdentity()

	for _, tc := range []struct {
		name             string
		caller           *astral.Identity
		handler, service bool
		blueprint        bool
	}{
		{"the hosted app", app, true, true, true},
		{"the node", n.Identity(), false, false, true},
		{"an identity with no hosting contract", stranger, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := core.NewClientAs(n.Node, tc.caller)

			err := apphostclient.New(n.Identity(), client).RegisterHandler(ctx, "tcp:127.0.0.1:9", astral.NewNonce())
			checkAllowed(t, "apphost.register_handler", err, tc.handler)

			sctx, stop := ctx.WithCancel()
			defer stop()
			available := func(*astral.Context, *astral.Identity, string) (*services.Update, error) {
				return &services.Update{Available: true}, nil
			}
			_, err = servicesclient.New(n.Identity(), client).Advertise(sctx, []string{"player"}, available)
			checkAllowed(t, "services.advertise", err, tc.service)

			checkAllowed(t, "objects.register_blueprint", registerNoBlueprint(ctx, client, n.Identity()), tc.blueprint)
		})
	}
}

// registerNoBlueprint calls objects.register_blueprint on node as client with an empty batch, and returns the
// refusal it answers, or nil once the batch ends.
func registerNoBlueprint(ctx *astral.Context, client *astrald.Client, node *astral.Identity) error {
	ch, err := client.WithTarget(node).QueryChannel(ctx, objectsapi.MethodRegisterBlueprint, nil)
	if err != nil {
		return err
	}
	defer ch.Close()
	// why a goroutine: a refusing op writes before it reads.
	go ch.Send(&astral.EOS{})
	return ch.Switch(channel.BreakOnEOS, channel.PassErrors, channel.WithContext(ctx))
}

func checkAllowed(t *testing.T, op string, err error, allowed bool) {
	t.Helper()
	refused := err != nil && strings.Contains(err.Error(), authapi.ErrNotPermitted.Error())
	switch {
	case allowed && err != nil:
		t.Errorf("%s: %v; want it allowed", op, err)
	case !allowed && !refused:
		t.Errorf("%s: %v; want %q", op, err, authapi.ErrNotPermitted)
	}
}

// TestHostedAppRegistersProvidersOnABootedNode: an app whose hosting contract carries no other clause registers a
// describer, a finder and a searcher, and holds indexing.register_indexer_action; an identity with no hosting
// contract does none of it.
//
// note: nodetest loads no indexing module, so the indexer is asked of the node's auth module.
func TestHostedAppRegistersProvidersOnABootedNode(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	token, err := n.Modules().Find(apphost.ModuleName).(apphost.Module).ProvisionApp(ctx, nil)
	if err != nil {
		t.Fatalf("provision an app: %v", err)
	}
	authority := n.Modules().Find(authmod.ModuleName).(authmod.Module)

	for _, tc := range []struct {
		name    string
		caller  *astral.Identity
		allowed bool
	}{
		{"the hosted app", token.Identity, true},
		{"an identity with no hosting contract", astral.GenerateIdentity(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects := objectsclient.New(n.Identity(), core.NewClientAs(n.Node, tc.caller))

			_, err := objects.RegisterDescriber(ctx, 0)
			checkAllowed(t, "objects.register_describer", err, tc.allowed)
			_, err = objects.RegisterFinder(ctx, 0)
			checkAllowed(t, "objects.register_finder", err, tc.allowed)
			_, err = objects.RegisterSearcher(ctx, 0)
			checkAllowed(t, "objects.register_searcher", err, tc.allowed)

			indexer := &indexing.RegisterIndexerAction{Check: authapi.NewCheck(tc.caller)}
			if got := authority.Authorize(ctx, indexer); got != tc.allowed {
				t.Errorf("indexing.register_indexer_action = %v, want %v", got, tc.allowed)
			}
		})
	}
}

// TestHoldObjectOnABootedNode: on a claimed node the user and the node hold an object; an app the node hosts is
// refused.
func TestHoldObjectOnABootedNode(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	userID := n.Bootstrap("").Identity
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	token, err := n.Modules().Find(apphost.ModuleName).(apphost.Module).ProvisionApp(ctx, nil)
	if err != nil {
		t.Fatalf("provision an app: %v", err)
	}
	held := &astral.ObjectID{Size: 1, Hash: [32]byte{0x48}}

	for _, tc := range []struct {
		name    string
		caller  *astral.Identity
		allowed bool
	}{
		{"the user", userID, true},
		{"the node", n.Identity(), true},
		{"the hosted app", token.Identity, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := apphostclient.New(n.Identity(), core.NewClientAs(n.Node, tc.caller)).HoldObject(ctx, held)
			checkAllowed(t, "apphost.hold_object", err, tc.allowed)
		})
	}
}
