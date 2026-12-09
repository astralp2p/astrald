package user_test

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
)

// TestRelayAdmissionStillGuardsIndex: AdmitRelayContract guards the auth
// index of a running node. A claimed node indexes the relay-for contract of
// an app it hosts, and refuses the relay-for contract of an app hosted by a
// node outside its swarm.
func TestRelayAdmissionStillGuardsIndex(t *testing.T) {
	n := nodetest.Run(t, connectConfig)
	n.Bootstrap("")
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	hosted, hostedApp := relayFor(t, n.Identity())
	if _, err := authOf(n).SignSubject(ctx, hosted); err != nil {
		t.Fatalf("n signs as the subject: %v", err)
	}
	if err := authOf(n).IndexContract(ctx, hosted); err != nil {
		t.Fatalf("n indexes the relay contract of an app it hosts: %v", err)
	}
	if !indexHoldsRelayFor(t, n, hostedApp) {
		t.Fatal("the index of n lacks the relay contract of an app it hosts")
	}

	outsiderKey := secp256k1.New()
	foreign, foreignApp := relayFor(t, secp256k1.Identity(secp256k1.PublicKey(outsiderKey)))
	var err error
	if foreign.SubjectSig, err = secp256k1sig.SignASN1(outsiderKey, foreign.SignableHash()); err != nil {
		t.Fatalf("sign as the outsider: %v", err)
	}
	if err = authOf(n).IndexContract(ctx, foreign); !errors.Is(err, authmod.ErrNotAdmitted) {
		t.Fatalf("n indexes the relay contract of an app an outsider hosts: %v; want %v", err, authmod.ErrNotAdmitted)
	}
	if indexHoldsRelayFor(t, n, foreignApp) {
		t.Fatal("the index of n holds the relay contract of an app an outsider hosts")
	}
}

// relayFor returns a relay-for contract that a new app issued to subject,
// signed by the app alone, and the app's identity.
func relayFor(t *testing.T, subject *astral.Identity) (*auth.SignedContract, *astral.Identity) {
	t.Helper()

	key := secp256k1.New()
	app := secp256k1.Identity(secp256k1.PublicKey(key))
	sc := &auth.SignedContract{Contract: &auth.Contract{
		Issuer:    app,
		Subject:   subject,
		Permits:   []*auth.Permit{{Action: astral.String8(nodes.RelayForAction{}.ObjectType())}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}}
	var err error
	if sc.IssuerSig, err = secp256k1sig.SignASN1(key, sc.SignableHash()); err != nil {
		t.Fatalf("sign as the app: %v", err)
	}
	return sc, app
}
