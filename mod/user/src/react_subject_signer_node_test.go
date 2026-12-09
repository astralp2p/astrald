package user_test

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestHostSignsProposalOfItsRequestAsItsApp: node b files a ContractRequest
// for an app it hosts, and member a proposes a contract to the app that
// answers it. The proposal reaches b through sync, the subject signer of b
// signs it with the app's key, and the signature reaches a through sync.
func TestHostSignsProposalOfItsRequestAsItsApp(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	b := runMember(t, a, string(claim.Mnemonic))
	a.AddEndpoint(b)
	storeA, storeB := swarmStoreOf(t, a), swarmStoreOf(t, b)
	waitActiveContract(t, storeB)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	app := provisionApp(t, b)
	r := user.NewContractRequest(b.Identity(), app, []*auth.Permit{{Action: astral.String8(auth.SeeObjectsAction{}.ObjectType())}})
	requestID, err := storeB.Add(ctx, &user.SignedContractRequest{ContractRequest: r, FiledBySig: signAsNode(t, ctx, b, r)})
	if err != nil {
		t.Fatalf("b files the request: %v", err)
	}

	c := &auth.Contract{Issuer: a.Identity(), Subject: app, Permits: r.Permits, ExpiresAt: astral.Time(time.Now().Add(time.Hour)), RequestID: requestID}
	p := &user.ContractProposal{Contract: c, ProposedBy: a.Identity()}
	proposalID, err := storeA.Add(ctx, &user.SignedContractProposal{ContractProposal: p, ProposedBySig: signAsNode(t, ctx, a, p)})
	if err != nil {
		t.Fatalf("a proposes the contract: %v", err)
	}

	var sig *user.ContractSignature
	nodetest.WaitFor(t, "a holds the signature of the app", func() bool {
		sig = signatureIn(storeA, proposalID, app)
		return sig != nil
	})
	if err := secp256k1sig.VerifyASN1(secp256k1.FromIdentity(app), c.SignableHash(), sig.Sig); err != nil {
		t.Errorf("the signature of the app does not verify against the contract body: %v", err)
	}
}

// signAsNode signs obj with the node key of n.
func signAsNode(t *testing.T, ctx *astral.Context, n *nodetest.Node, obj crypto.SignableTextObject) *crypto.Signature {
	t.Helper()

	sig, err := n.Modules().Find("crypto").(cryptomod.Module).Sign(ctx, secp256k1.FromIdentity(n.Identity()), obj)
	if err != nil {
		t.Fatalf("sign as %v: %v", n.Identity(), err)
	}
	return sig
}

// signatureIn returns the signature of signer on the proposal proposalID in
// store, or nil.
func signatureIn(store *swarmstate.Store, proposalID *astral.ObjectID, signer *astral.Identity) (found *user.ContractSignature) {
	store.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		s, ok := obj.(*user.ContractSignature)
		if ok && s.ProposalID.IsEqual(proposalID) && s.Signer.IsEqual(signer) {
			found = s
		}
		return found == nil
	})
	return found
}
