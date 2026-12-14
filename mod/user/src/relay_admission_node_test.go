package user_test

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
)

// TestRelayAdmissionStillGuardsIndex: admitToIndex guards the auth index of
// a running node. A claimed node indexes the hosted_app contract it issues an
// app it hosts, and refuses the hosted_app contract a node outside its swarm
// issues an app.
func TestRelayAdmissionStillGuardsIndex(t *testing.T) {
	n := nodetest.Run(t, connectConfig)
	n.Bootstrap("")
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	hosted, hostedApp := hostedAppTo(t, n.Identity())
	if _, err := authOf(n).SignIssuer(ctx, hosted); err != nil {
		t.Fatalf("n signs as the issuer: %v", err)
	}
	if err := authOf(n).IndexContract(ctx, hosted); err != nil {
		t.Fatalf("n indexes the hosted_app contract of an app it hosts: %v", err)
	}
	if !indexHoldsHostedApp(t, n, hostedApp) {
		t.Fatal("the index of n lacks the hosted_app contract of an app it hosts")
	}

	outsiderKey := secp256k1.New()
	foreign, foreignApp := hostedAppTo(t, secp256k1.Identity(secp256k1.PublicKey(outsiderKey)))
	var err error
	if foreign.IssuerSig, err = secp256k1sig.SignASN1(outsiderKey, foreign.SignableHash()); err != nil {
		t.Fatalf("sign as the outsider: %v", err)
	}
	if err = authOf(n).IndexContract(ctx, foreign); !errors.Is(err, authmod.ErrNotAdmitted) {
		t.Fatalf("n indexes the hosted_app contract of an app an outsider hosts: %v; want %v", err, authmod.ErrNotAdmitted)
	}
	if indexHoldsHostedApp(t, n, foreignApp) {
		t.Fatal("the index of n holds the hosted_app contract of an app an outsider hosts")
	}
}

// TestNoNodeRelaysAsTheUser: a node that holds the user key can sign a
// hosted_app contract from itself to the user, both signatures valid. Its
// index refuses it, so a relay as the user, which a peer admits only under
// such a contract, is refused (child 10).
func TestNoNodeRelaysAsTheUser(t *testing.T) {
	n := nodetest.Run(t, connectConfig)
	userID := n.Bootstrap("").Identity
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	sc := &auth.SignedContract{Contract: apphostmod.NewHostedAppContract(n.Identity(), userID, time.Hour)}
	if err := authOf(n).SignContract(ctx, sc); err != nil {
		t.Fatalf("n signs the hosted_app contract to the user with both keys: %v", err)
	}
	if err := authOf(n).VerifyContract(sc); err != nil {
		t.Fatalf("verify both signatures: %v", err)
	}
	if err := authOf(n).IndexContract(ctx, sc); !errors.Is(err, authmod.ErrNotAdmitted) {
		t.Fatalf("n indexes a hosted_app contract to the user: %v; want %v", err, authmod.ErrNotAdmitted)
	}
	if indexHoldsHostedApp(t, n, userID) {
		t.Fatal("the index of n holds a hosted_app contract to the user")
	}
	relayAsUser := &apphost.HostedAppAction{Action: auth.NewAction(userID), Host: n.Identity()}
	if authOf(n).Authorize(ctx, relayAsUser) {
		t.Fatal("auth admits n relaying as the user")
	}
}

// hostedAppTo returns the hosted_app contract that host issues to a new app,
// signed by the app alone as its subject, and the app's identity.
func hostedAppTo(t *testing.T, host *astral.Identity) (*auth.SignedContract, *astral.Identity) {
	t.Helper()

	key := secp256k1.New()
	app := secp256k1.Identity(secp256k1.PublicKey(key))
	sc := &auth.SignedContract{Contract: apphostmod.NewHostedAppContract(host, app, time.Hour)}
	var err error
	if sc.SubjectSig, err = secp256k1sig.SignASN1(key, sc.SignableHash()); err != nil {
		t.Fatalf("sign as the app: %v", err)
	}
	return sc, app
}
