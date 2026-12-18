package user_test

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
)

// TestRelayAdmissionStillGuardsIndex: admitToIndex guards the auth index of
// a running node. A claimed node indexes the hosted_app contract of
// an app it hosts, and refuses the hosted_app contract of an app hosted by a
// node outside its swarm.
func TestRelayAdmissionStillGuardsIndex(t *testing.T) {
	n := nodetest.Run(t, connectConfig)
	n.Bootstrap("")
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	hosted, hostedApp := hostedBy(t, n.Identity())
	if _, err := authOf(n).SignIssuer(ctx, hosted); err != nil {
		t.Fatalf("n signs as the issuer: %v", err)
	}
	if err := authOf(n).IndexContract(ctx, hosted); err != nil {
		t.Fatalf("n indexes the hosted_app contract of an app it hosts: %v", err)
	}
	if !indexHoldsHostedApp(t, n, hostedApp) {
		t.Fatal("the index of n lacks the hosted_app contract of an app it hosts")
	}

	outsiderKey := secp256k1api.New()
	foreign, foreignApp := hostedBy(t, secp256k1api.Identity(secp256k1api.PublicKey(outsiderKey)))
	var err error
	if foreign.IssuerSig, err = secp256k1mod.SignASN1(outsiderKey, foreign.SignableHash()); err != nil {
		t.Fatalf("sign as the outsider: %v", err)
	}
	if err = authOf(n).IndexContract(ctx, foreign); !errors.Is(err, authmod.ErrNotAdmitted) {
		t.Fatalf("n indexes the hosted_app contract of an app an outsider hosts: %v; want %v", err, authmod.ErrNotAdmitted)
	}
	if indexHoldsHostedApp(t, n, foreignApp) {
		t.Fatal("the index of n holds the hosted_app contract of an app an outsider hosts")
	}
}

// hostedBy returns a hosted_app contract from host to a new app, signed by
// the app alone, and the app's identity.
func hostedBy(t *testing.T, host *astral.Identity) (*authapi.SignedContract, *astral.Identity) {
	t.Helper()

	key := secp256k1api.New()
	app := secp256k1api.Identity(secp256k1api.PublicKey(key))
	sc := &authapi.SignedContract{Contract: &authapi.Contract{
		Issuer:    host,
		Subject:   app,
		Clauses:   []*authapi.Clause{{Type: astral.String8(apphost.HostedIdentityRole{}.ObjectType())}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}}
	var err error
	if sc.SubjectSig, err = secp256k1mod.SignASN1(key, sc.SignableHash()); err != nil {
		t.Fatalf("sign as the app: %v", err)
	}
	return sc, app
}
