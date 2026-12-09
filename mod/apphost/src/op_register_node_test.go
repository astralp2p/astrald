package apphost_test

import (
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// registerOn calls apphost.register on n with the nonce, as a local caller,
// and returns the access token it answers.
func registerOn(t *testing.T, n *nodetest.Node, nonce string) *apphost.AccessToken {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	ch, err := core.NewClientAs(n.Node, n.Identity()).WithTarget(n.Identity()).
		QueryChannel(ctx, apphost.MethodRegister, query.Args{"nonce": nonce})
	if err != nil {
		t.Fatalf("query apphost.register on %v: %v", n.Identity(), err)
	}
	defer ch.Close()

	if err = ch.Send(&apphost.RegisterRequest{Name: "app"}); err != nil {
		t.Fatalf("send the register request: %v", err)
	}
	var token *apphost.AccessToken
	err = ch.Switch(channel.Expect(&token), channel.PassErrors, channel.WithContext(ctx))
	if err != nil || token == nil {
		t.Fatalf("apphost.register on %v answered %v, %v; want an access token", n.Identity(), token, err)
	}
	return token
}

// registeredApps returns the number of apps n minted for a registration
// request: the RelayFor contracts to n that name a request.
func registeredApps(t *testing.T, n *nodetest.Node) (count int) {
	t.Helper()
	list, err := n.Modules().Find("auth").(authmod.Module).SignedContracts().
		WithSubject(n.Identity()).WithAction(&nodes.RelayForAction{}).Find(astral.NewContext(nil))
	if err != nil {
		t.Fatalf("find the relay contracts of %v: %v", n.Identity(), err)
	}
	for _, sc := range list {
		if sc.RequestID != nil {
			count++
		}
	}
	return count
}

// TestRegisterTwiceWithOneNonceIsOneAppAcrossRestart: the node of the user
// approves its own registration and answers a token. After a restart, a call
// with the same nonce re-attaches to the request and receives a token of the
// same app, and the node has minted one app.
func TestRegisterTwiceWithOneNonceIsOneAppAcrossRestart(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	n.Bootstrap("")
	first := registerOn(t, n, "k7m2q5x9")

	n.Restart()
	second := registerOn(t, n, "k7m2q5x9")

	if !second.Identity.IsEqual(first.Identity) || second.Token == first.Token {
		t.Fatalf("the calls received tokens of %v and %v; want two tokens of one app", first.Identity, second.Identity)
	}
	if got := registeredApps(t, n); got != 1 {
		t.Fatalf("%v minted %d apps; want 1", n.Identity(), got)
	}
}
