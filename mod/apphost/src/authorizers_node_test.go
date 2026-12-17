package apphost_test

import (
	"strings"
	"testing"

	apphostclient "github.com/astralp2p/astral-go/api/apphost/client"
	authapi "github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/services"
	servicesclient "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	"github.com/astralp2p/astrald/mod/apphost"
)

// TestHostedAppServesOnABootedNode: on a node wired as astrald wires it, an app whose hosting contract carries no
// other clause registers a handler, advertises a service and registers blueprints. The node identity is refused
// the handler and the service, and an identity with no hosting contract is refused all three.
func TestHostedAppServesOnABootedNode(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	token, err := n.Modules().Find(apphost.ModuleName).(apphost.Module).ProvisionApp(ctx, nil, false)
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
