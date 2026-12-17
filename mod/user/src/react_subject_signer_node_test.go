package user_test

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestMemberProposalToAppGetsNoAppSignature: Member c proposes a contract
// from itself to an app that Member b hosts, which names the ContractRequest
// b filed for the app, and signs it as the issuer. b never signs it as the
// app: once the user approves the request on Privileged node a, SwarmAwait of
// the request on b returns b's link to the app, and no contract to the app
// comes from c.
//
// why b holds the signature of c before the approval: a b that signed as the
// app would sign at once, before the app link the test waits for.
func TestMemberProposalToAppGetsNoAppSignature(t *testing.T) {
	a, b, c := runChainTrio(t)
	storeB, storeC := swarmStoreOf(t, b), swarmStoreOf(t, c)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	app := provisionApp(t, b)
	requestID := fileContractRequest(t, b, app, seeObjects)
	permits := []*auth.Permit{{Action: astral.String8(seeObjects)}}
	contract := &auth.Contract{Issuer: c.Identity(), Subject: app, Permits: permits, ExpiresAt: astral.Time(time.Now().Add(time.Hour)), RequestID: requestID}
	p := &user.ContractProposal{Contract: contract, ProposedBy: c.Identity()}
	proposalID := addEntry(t, ctx, storeC, &user.SignedContractProposal{ContractProposal: p, ProposedBySig: signAsNode(t, ctx, c, p)})
	addEntry(t, ctx, storeC, &user.ContractSignature{ProposalID: proposalID, Signer: c.Identity(), Sig: signAsNode(t, ctx, c, contract)})
	nodetest.WaitFor(t, "b holds the signature of c", func() bool {
		return signatureIn(storeB, proposalID, c.Identity()) != nil
	})

	answerAsUser(t, a, requestID)
	res, err := usersOf(b).SwarmAwait(ctx, requestID, nil)
	if err != nil {
		t.Fatalf("SwarmAwait of the request on b: %v", err)
	}
	link, ok := res.(*auth.SignedContract)
	if !ok || link.IsNil() {
		t.Fatalf("SwarmAwait on b returned %v; want a contract", res)
	}
	if !link.Issuer.IsEqual(b.Identity()) || !link.Subject.IsEqual(app) {
		t.Fatalf("SwarmAwait on b returned the contract %v → %v; want b's link to the app", link.Issuer, link.Subject)
	}
	awaitAppLink(t, requestID, app, swarmStoreOf(t, a), storeB, storeC)
	for name, store := range map[string]*swarmstate.Store{"b": storeB, "c": storeC} {
		if signatureIn(store, proposalID, app) != nil {
			t.Errorf("%v holds a signature of the app on the proposal of c; want none", name)
		}
		if from := issuersTo(store, app); len(from) != 1 || !from[0].IsEqual(b.Identity()) {
			t.Errorf("%v holds contracts to the app from %v; want b alone", name, from)
		}
	}
}

// signAsNode signs obj with the node key of n.
func signAsNode(t *testing.T, ctx *astral.Context, n *nodetest.Node, obj cryptoapi.SignableTextObject) *cryptoapi.Signature {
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
