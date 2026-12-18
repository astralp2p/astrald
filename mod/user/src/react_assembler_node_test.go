package user_test

import (
	"slices"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestProposalSignedByBothPartiesAssemblesOnThirdNode: member a proposes a
// contract from itself to member b and signs it as the issuer on its node; b
// signs it as the subject on its node. Node c, where the test adds nothing,
// holds and indexes the contract built from the proposal and the two
// signatures, and after the nodes settle no node holds a second contract of
// the proposal, so every assembler built the same bytes.
func TestProposalSignedByBothPartiesAssemblesOnThirdNode(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	b := runClaimed(t, string(claim.Mnemonic))
	admitMember(t, a, b)
	c := runClaimed(t, string(claim.Mnemonic))
	admitMember(t, a, c)
	storeA, storeB, storeC := swarmStoreOf(t, a), swarmStoreOf(t, b), swarmStoreOf(t, c)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	// why no RequestID: b filed no request, so its subject signer adds no
	// second signature.
	body := &authapi.Contract{
		Issuer:    a.Identity(),
		Subject:   b.Identity(),
		Clauses:   []*authapi.Clause{{Type: astral.String8(objectsapi.ReadObjectAction{}.ObjectType())}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}
	p := &user.ContractProposal{Contract: body, ProposedBy: a.Identity()}
	proposal := &user.SignedContractProposal{ContractProposal: p, ProposedBySig: signAsNode(t, ctx, a, p)}
	proposalID := addEntry(t, ctx, storeA, proposal)
	issuerSig := &user.ContractSignature{ProposalID: proposalID, Signer: a.Identity(), Sig: signAsNode(t, ctx, a, body)}
	addEntry(t, ctx, storeA, issuerSig)

	nodetest.WaitFor(t, "b holds the proposal", func() bool { return storeB.Has(proposalID) })
	subjectSig := &user.ContractSignature{ProposalID: proposalID, Signer: b.Identity(), Sig: signAsNode(t, ctx, b, body)}
	addEntry(t, ctx, storeB, subjectSig)

	want, err := astral.ResolveObjectID(user.AssembleContract(proposal, []*user.ContractSignature{issuerSig, subjectSig}))
	if err != nil {
		t.Fatal(err)
	}
	nodetest.WaitFor(t, "c holds the contract", func() bool { return storeC.Has(want) })
	nodetest.WaitFor(t, "c indexes the contract in auth", func() bool {
		return slices.ContainsFunc(indexedContracts(t, ctx, c, body), want.IsEqual)
	})
	nodetest.WaitFor(t, "a and b hold the contract", func() bool { return storeA.Has(want) && storeB.Has(want) })

	// why the wait: an assembler that built other bytes adds a second
	// contract in its pass after the last signature reached it.
	time.Sleep(usersrc.AbsenceWindowForTest)
	for name, store := range map[string]*swarmstate.Store{"a": storeA, "b": storeB, "c": storeC} {
		if got := contractsOf(t, store, body); len(got) != 1 || !got[0].IsEqual(want) {
			t.Errorf("%v holds the contracts %v of the proposal, want [%v]", name, got, want)
		}
	}
}

// addEntry adds obj to store and returns its ID.
func addEntry(t *testing.T, ctx *astral.Context, store *swarmstate.Store, obj astral.Object) *astral.ObjectID {
	t.Helper()
	id, err := store.Add(ctx, obj)
	if err != nil {
		t.Fatalf("add a %v: %v", obj.ObjectType(), err)
	}
	return id
}

// contractsOf returns the IDs of the contracts in store whose body is body.
func contractsOf(t *testing.T, store *swarmstate.Store, body *authapi.Contract) (ids []*astral.ObjectID) {
	t.Helper()
	bodyID := resolveID(t, body)
	store.Each(func(id *astral.ObjectID, obj astral.Object) bool {
		if sc, ok := obj.(*authapi.SignedContract); ok && resolveID(t, sc.Contract).IsEqual(bodyID) {
			ids = append(ids, id)
		}
		return true
	})
	return ids
}

// indexedContracts returns the IDs of the contracts in the auth index of n
// between the parties of body.
func indexedContracts(t *testing.T, ctx *astral.Context, n *nodetest.Node, body *authapi.Contract) (ids []*astral.ObjectID) {
	t.Helper()
	found, err := n.Modules().Find("auth").(authmod.Module).SignedContracts().
		WithIssuer(body.Issuer).WithSubject(body.Subject).Find(ctx)
	if err != nil {
		t.Fatalf("find the indexed contracts: %v", err)
	}
	for _, sc := range found {
		ids = append(ids, resolveID(t, sc))
	}
	return ids
}

func resolveID(t *testing.T, obj astral.Object) *astral.ObjectID {
	t.Helper()
	id, err := astral.ResolveObjectID(obj)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
