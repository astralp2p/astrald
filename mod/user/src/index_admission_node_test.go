package user_test

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
)

// TestIndexAdmitsNodeIssuedPermitContractOnUnclaimedNode: an unclaimed node
// indexes the node->app permit contract that ProvisionApp writes, the path
// sys.register_manager takes on a fresh node, although its store anchors
// nothing.
//
// why a permit: ProvisionApp writes the contract only for the permits it is
// given, as sys.register_manager gives it the manager's.
func TestIndexAdmitsNodeIssuedPermitContractOnUnclaimedNode(t *testing.T) {
	n := nodetest.Run(t, connectConfig)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	// note: ProvisionApp fails when the index refuses the contract.
	permits := []*auth.Permit{{Action: astral.String8(auth.SeeObjectsAction{}.ObjectType())}}
	token, err := n.Modules().Find("apphost").(apphostmod.Module).ProvisionApp(ctx, permits, false)
	if err != nil {
		t.Fatalf("provision an app with a permit: %v", err)
	}
	app := token.Identity

	contracts, err := authOf(n).SignedContracts().
		WithIssuer(n.Identity()).
		WithSubject(app).
		Find(astral.NewContext(nil))
	if err != nil {
		t.Fatalf("find the contracts of the node to the app: %v", err)
	}
	if len(contracts) == 0 {
		t.Fatal("the index lacks the permit contract of the node to the app")
	}
}

// TestIndexStillRefusesForeignContractOnClaimedNode: a claimed node refuses
// to index a contract between two identities outside its swarm, though both
// signatures verify, and indexes the same contract issued by its user.
func TestIndexStillRefusesForeignContractOnClaimedNode(t *testing.T) {
	n := nodetest.Run(t, connectConfig)
	userID := n.Bootstrap("").Identity
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	issuerKey, subjectKey := secp256k1.New(), secp256k1.New()
	subject := keyIdentity(subjectKey)
	foreign := readContract(keyIdentity(issuerKey), subject)
	foreign.IssuerSig = signContract(t, issuerKey, foreign)
	foreign.SubjectSig = signContract(t, subjectKey, foreign)
	if err := authOf(n).IndexContract(ctx, foreign); !errors.Is(err, authmod.ErrNotAdmitted) {
		t.Fatalf("index a contract between strangers: %v; want %v", err, authmod.ErrNotAdmitted)
	}

	// why the control: the refusal must come from the rule, not from a
	// contract the index could never hold.
	anchored := readContract(userID, subject)
	if _, err := authOf(n).SignIssuer(ctx, anchored); err != nil {
		t.Fatalf("n signs as the user: %v", err)
	}
	anchored.SubjectSig = signContract(t, subjectKey, anchored)
	if err := authOf(n).IndexContract(ctx, anchored); err != nil {
		t.Fatalf("index the contract the user issued: %v", err)
	}
}

// readContract returns an unsigned contract from issuer to subject with one
// objects read permit, valid for an hour.
func readContract(issuer, subject *astral.Identity) *auth.SignedContract {
	return &auth.SignedContract{Contract: &auth.Contract{
		Issuer:    issuer,
		Subject:   subject,
		Permits:   []*auth.Permit{{Action: astral.String8(auth.SeeObjectsAction{}.ObjectType())}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}}
}

// signContract signs sc with key.
func signContract(t *testing.T, key *crypto.PrivateKey, sc *auth.SignedContract) *crypto.Signature {
	t.Helper()
	sig, err := secp256k1sig.SignASN1(key, sc.SignableHash())
	if err != nil {
		t.Fatalf("sign the contract: %v", err)
	}
	return sig
}

// keyIdentity returns the identity of key.
func keyIdentity(key *crypto.PrivateKey) *astral.Identity {
	return secp256k1.Identity(secp256k1.PublicKey(key))
}
