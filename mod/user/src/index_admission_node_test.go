package user_test

import (
	"errors"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	"github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
)

// TestIndexAdmitsNodeIssuedClauseContractOnUnclaimedNode: an unclaimed node
// indexes the hosted_app contract ProvisionApp writes, the path
// sys.register_manager takes on a fresh node, although its store anchors
// nothing.
func TestIndexAdmitsNodeIssuedClauseContractOnUnclaimedNode(t *testing.T) {
	n := nodetest.Run(t, connectConfig)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	// note: ProvisionApp fails when the index refuses the contract.
	clauses := []*authapi.Clause{{Type: astral.String8(objectsapi.ReadObjectAction{}.ObjectType())}}
	token, err := n.Modules().Find("apphost").(apphost.Module).ProvisionApp(ctx, clauses)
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

	issuerKey, subjectKey := secp256k1api.New(), secp256k1api.New()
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
func readContract(issuer, subject *astral.Identity) *authapi.SignedContract {
	return &authapi.SignedContract{Contract: &authapi.Contract{
		Issuer:    issuer,
		Subject:   subject,
		Clauses:   []*authapi.Clause{{Type: astral.String8(objectsapi.ReadObjectAction{}.ObjectType())}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}}
}

// signContract signs sc with key.
func signContract(t *testing.T, key *crypto.PrivateKey, sc *authapi.SignedContract) *crypto.Signature {
	t.Helper()
	sig, err := secp256k1mod.SignASN1(key, sc.SignableHash())
	if err != nil {
		t.Fatalf("sign the contract: %v", err)
	}
	return sig
}

// keyIdentity returns the identity of key.
func keyIdentity(key *crypto.PrivateKey) *astral.Identity {
	return secp256k1api.Identity(secp256k1api.PublicKey(key))
}
