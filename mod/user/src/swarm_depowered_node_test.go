package user_test

import (
	"fmt"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestDepoweredEntryStaysInSetAndIsNotActedOn: Privileged member x answers a
// request of Member host b with its Approval, its proposal of the link x → b
// and its signature as the issuer. The three reach b, and the user's
// Expulsion of x reaches b before the request does. The Approval enters after
// the request, on which it rests. Every set then holds the
// whole batch of x, and b signs neither the proposal of x nor builds a
// contract from it, while it builds the contract of the Privileged node a,
// which the user asks to approve the same request. With no expulsion, b signs
// the proposal of x and the contract is built.
//
// why the request after the proposal: b reads its proposals when the request
// arrives, so the Expulsion and the proposal and signature of x are in its set
// before b may sign.
// why a contract of a as the end: b reads the proposal of x in the passes the
// request starts, and the proposal of a follows the request, so once the
// contract of a is in both sets, every pass that could sign for x has run.
// why x holds no node: only its key signs, and the sets admit the batch on
// its membership alone.
func TestDepoweredEntryStaysInSetAndIsNotActedOn(t *testing.T) {
	for _, expelled := range []bool{true, false} {
		t.Run(fmt.Sprintf("expelled %v", expelled), func(t *testing.T) {
			a, b := runJoinedPair(t)
			userID := activeContractOf(a).Issuer
			storeA, storeB := swarmStoreOf(t, a), swarmStoreOf(t, b)
			ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
			defer cancel()

			xKey := secp256k1api.New()
			addEntry(t, ctx, storeB, privilegedMembershipOf(t, ctx, a, userID, xKey))
			if expelled {
				addEntry(t, ctx, storeB, expulsionOf(t, ctx, a, userID, secp256k1api.Identity(secp256k1api.PublicKey(xKey))))
			}
			r := user.NewContractRequest(b.Identity(), astral.GenerateIdentity(), []*authapi.Clause{{Type: astral.String8(objectsapi.ReadObjectAction{}.ObjectType())}})
			request := &user.SignedContractRequest{ContractRequest: r, FiledBySig: signAsNode(t, ctx, b, r)}
			batch, body := batchOf(t, xKey, request)
			for _, e := range batch[1:] {
				addEntry(t, ctx, storeB, e)
			}
			addEntry(t, ctx, storeB, request)
			addEntry(t, ctx, storeB, batch[0])

			requestID := resolveID(t, request)
			answerAsUser(t, a, requestID)
			nodetest.WaitFor(t, "a and b hold the contract of a", func() bool {
				return contractOf(storeA, a.Identity(), requestID) != nil && contractOf(storeB, a.Identity(), requestID) != nil
			})
			wantContracts := 0
			if !expelled {
				wantContracts = 1
			}
			nodetest.WaitFor(t, "a and b hold the batch and the contracts of x", func() bool {
				return holdsAll(storeA, batch) && len(contractsOf(t, storeA, body)) == wantContracts && len(contractsOf(t, storeB, body)) == wantContracts
			})
			if signed := signatureIn(storeB, resolveID(t, batch[1]), b.Identity()) != nil; signed == expelled {
				t.Errorf("b signed the proposal of x: %v; want %v", signed, !expelled)
			}
			if !holdsAll(storeB, batch) {
				t.Error("b lost an entry of the batch of x")
			}
		})
	}
}

// holdsAll reports whether store holds every entry of entries.
func holdsAll(store *swarmstate.Store, entries []astral.Object) bool {
	for _, e := range entries {
		if id, err := astral.ResolveObjectID(e); err != nil || !store.Has(id) {
			return false
		}
	}
	return true
}

// privilegedMembershipOf returns the Membership with the manager role that
// userID issues to the identity of key, signed by node n, which holds the key
// of userID, and by key.
func privilegedMembershipOf(t *testing.T, ctx *astral.Context, n *nodetest.Node, userID *astral.Identity, key *cryptoapi.PrivateKey) *authapi.SignedContract {
	t.Helper()

	c, err := user.NewMembership(userID, secp256k1api.Identity(secp256k1api.PublicKey(key)), nil, astral.Time(time.Now().Add(time.Hour)), managerRole)
	if err != nil {
		t.Fatal(err)
	}
	sc := &authapi.SignedContract{Contract: c}
	if _, err := n.Modules().Find("auth").(authmod.Module).SignIssuer(ctx, sc); err != nil {
		t.Fatalf("sign as the user: %v", err)
	}
	if sc.SubjectSig, err = secp256k1mod.SignASN1(key, sc.SignableHash()); err != nil {
		t.Fatalf("sign as the member: %v", err)
	}
	return sc
}

// expulsionOf returns the expulsion of subject that userID issues, signed by
// node n, which holds the key of userID.
func expulsionOf(t *testing.T, ctx *astral.Context, n *nodetest.Node, userID, subject *astral.Identity) *user.SignedExpulsion {
	t.Helper()

	e := &user.Expulsion{Issuer: userID, Subject: subject, ExpelledAt: astral.Now()}
	sig, err := n.Modules().Find("crypto").(cryptomod.Module).Sign(ctx, secp256k1api.FromIdentity(userID), e)
	if err != nil {
		t.Fatalf("sign as the user: %v", err)
	}
	return &user.SignedExpulsion{Expulsion: e, IssuerSig: sig}
}

// batchOf returns the answer of the member with key to the request, as an
// approver writes it: its Approval, its proposal of the link to the filer of
// the request, and its signature as the issuer of that link. It returns the
// body of the link too.
func batchOf(t *testing.T, key *cryptoapi.PrivateKey, request *user.SignedContractRequest) ([]astral.Object, *authapi.Contract) {
	t.Helper()

	self := secp256k1api.Identity(secp256k1api.PublicKey(key))
	sign := func(obj cryptoapi.SignableTextObject) *cryptoapi.Signature {
		sig, err := secp256k1mod.SignASN1(key, obj.SignableHash())
		if err != nil {
			t.Fatalf("sign %v as %v: %v", obj.ObjectType(), self, err)
		}
		return sig
	}

	requestID := resolveID(t, request)
	a := user.NewApproval(self, requestID)
	body := &authapi.Contract{
		Issuer:    self,
		Subject:   request.FiledBy,
		Clauses:   []*authapi.Clause{{Type: request.Permits[0].Type, Delegation: 1}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
		RequestID: requestID,
	}
	p := &user.ContractProposal{Contract: body, ProposedBy: self}
	proposal := &user.SignedContractProposal{ContractProposal: p, ProposedBySig: sign(p)}
	issuerSig := &user.ContractSignature{ProposalID: resolveID(t, proposal), Signer: self, Sig: sign(body)}
	return []astral.Object{&user.SignedApproval{Approval: a, IssuerSig: sign(a)}, proposal, issuerSig}, body
}

// contractOf returns the contract of the request requestID that issuer issued
// and store holds, or nil.
func contractOf(store *swarmstate.Store, issuer *astral.Identity, requestID *astral.ObjectID) (found *authapi.SignedContract) {
	store.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*authapi.SignedContract)
		if ok && !sc.IsNil() && sc.Issuer.IsEqual(issuer) && sc.RequestID != nil && sc.RequestID.IsEqual(requestID) {
			found = sc
		}
		return found == nil
	})
	return found
}
