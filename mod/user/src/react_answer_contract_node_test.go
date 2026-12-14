package user_test

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestPrivilegedNodeAnswersPrivilegedHostContractRequest: Privileged host b
// files a ContractRequest for an app it hosts. The reactor of Privileged node
// a approves it once the request reaches a: it writes its Approval, its
// proposal of the link a → b, each permit delegable one hop and naming the
// request, and its signature on that link as the issuer. b receives the three
// through sync, signs the link as its subject, and both nodes hold the
// contract.
func TestPrivilegedNodeAnswersPrivilegedHostContractRequest(t *testing.T) {
	a, b := runJoinedPair(t, user.TierMember)
	grantPower(t, a, b, activeContractOf(a).Issuer, manageSwarmAction)
	storeA, storeB := swarmStoreOf(t, a), swarmStoreOf(t, b)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	app := provisionApp(t, b)
	r := user.NewContractRequest(b.Identity(), app, []*auth.Permit{{Action: astral.String8(auth.SeeObjectsAction{}.ObjectType())}})
	requestID := addEntry(t, ctx, storeB, &user.SignedContractRequest{ContractRequest: r, FiledBySig: signAsNode(t, ctx, b, r)})

	var p *user.SignedContractProposal
	nodetest.WaitFor(t, "b holds the proposal of a", func() bool {
		p = proposalIn(storeB, a.Identity(), requestID)
		return p != nil
	})
	proposalID := resolveID(t, p)
	nodetest.WaitFor(t, "b holds the Approval of a and its signature as the issuer", func() bool {
		return approvalIn(storeB, a.Identity(), requestID) && signatureIn(storeB, proposalID, a.Identity()) != nil
	})

	c := p.Contract
	if !c.Issuer.IsEqual(a.Identity()) || !c.Subject.IsEqual(b.Identity()) || !c.RequestID.IsEqual(requestID) {
		t.Fatalf("a proposed %v → %v for %v; want %v → %v for %v", c.Issuer, c.Subject, c.RequestID, a.Identity(), b.Identity(), requestID)
	}
	if len(c.Permits) != 1 || c.Permits[0].Action != r.Permits[0].Action || c.Permits[0].Delegation != 1 {
		t.Fatalf("a proposed the permits %v; want %v delegable one hop", c.Permits, r.Permits[0].Action)
	}

	// why the contract: the subject signature of b ends the flow, and a sync
	// still running when the test ends can reach the nodes of the next test.
	nodetest.WaitFor(t, "a and b hold the contract of the proposal", func() bool {
		return len(contractsOf(t, storeA, c)) == 1 && len(contractsOf(t, storeB, c)) == 1
	})
}

// TestPrivilegedNodeAnswersChainableActionsOnly: Privileged node a, wired as
// astrald wires it, may approve a ContractRequest of Privileged host b for a
// permit that a may issue, and for no other permit of the table. The reactor
// of a answers the allowed requests alone, and b builds their contracts.
//
// why the allowed requests last: a pass reads the whole set, so the pass that
// answers them has read every refused request.
//
// why the scoped ServiceDiscovery, ServeObjects and RegisterSigner permits are
// allowed: a issues each through an issuer clause of its own node, which
// answers one chain link above a caller (holdsPermit). Asked as a caller, a
// would hold none of them.
// why the unscoped ServiceDiscovery permit is refused: no request may ask for
// it (auth.ValidatePermit).
// why the object, hosting, connect and answer actions are refused: no request
// may ask for them (authmod.RequestablePermit), though the node clause of a
// passes the first four on a.
// note: the AdminNetwork link carries ConnectAction all the same. Its subject,
// and the app it passes the permit to, hold ConnectAction wherever they hold
// AdminNetwork (TestAdminNetworkLinkGivesConnectAction).
func TestPrivilegedNodeAnswersChainableActionsOnly(t *testing.T) {
	a, b := runJoinedPair(t, user.TierMember)
	grantPower(t, a, b, activeContractOf(a).Issuer, manageSwarmAction)
	storeA, storeB := swarmStoreOf(t, a), swarmStoreOf(t, b)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	app := provisionApp(t, b)
	discovery, serveObjects := services.ServiceDiscoveryAction{}.ObjectType(), auth.ServeObjectsAction{}.ObjectType()
	scope := &services.DiscoveryScope{Rules: []*services.DiscoveryRule{{Services: []astral.String8{"player"}}}}
	cases := []struct {
		name    string
		permit  *auth.Permit
		answers bool
	}{
		{"unscoped discovery", permitOf(discovery), false},
		{"store objects", permitOf(auth.StoreObjectsAction{}.ObjectType()), false},
		{"admin objects", permitOf(auth.AdminObjectsAction{}.ObjectType()), false},
		{"serve apps", permitOf(auth.ServeAppsAction{}.ObjectType()), false},
		{"connect", permitOf(nodes.ConnectAction{}.ObjectType()), false},
		{"approve app registration", permitOf(apphost.ApproveAppRegistrationAction{}.ObjectType()), false},
		{"approve contract request", permitOf(user.ApproveContractRequestAction{}.ObjectType()), false},
		{"see objects", permitOf(auth.SeeObjectsAction{}.ObjectType()), true},
		{"admin network", permitOf(auth.AdminNetworkAction{}.ObjectType()), true},
		{"scoped discovery", permitOf(discovery, scope), true},
		{"serve objects", permitOf(serveObjects), true},
		{"serve objects as an indexer", permitOf(serveObjects, astral.NewString8(string(auth.RoleIndexer))), true},
		{"register signer", permitOf(auth.RegisterSignerAction{}.ObjectType()), true},
	}
	ids := make([]*astral.ObjectID, len(cases))
	for i, c := range cases {
		r := user.NewContractRequest(b.Identity(), app, []*auth.Permit{c.permit})
		ids[i] = addEntry(t, ctx, storeB, &user.SignedContractRequest{ContractRequest: r, FiledBySig: signAsNode(t, ctx, b, r)})
		nodetest.WaitFor(t, "a holds the request for "+c.name, func() bool {
			_, ok := storeA.Get(ids[i])
			return ok
		})

		approve := &user.ApproveContractRequestAction{Action: auth.NewAction(a.Identity()), RequestID: ids[i]}
		if got := authOf(a).Authorize(ctx, approve); got != c.answers {
			t.Errorf("a may approve a request for %v: %v; want %v", c.name, got, c.answers)
		}
	}

	for i, c := range cases {
		if c.answers {
			awaitLinkContract(t, storeA, storeB, a.Identity(), ids[i])
		}
	}
	for i, c := range cases {
		if p := proposalIn(storeA, a.Identity(), ids[i]); !c.answers && p != nil {
			t.Errorf("a proposed %v for a request for %v; want no answer", p.Contract, c.name)
		}
	}
}

// TestHostAcceptsPrivilegedLinkForHostLocalAction: Member host b files a
// ContractRequest for ServeObjects, narrowed to the finder role, for an app it
// hosts, and the user approves it on Privileged node a. b reads the link
// a → b as its host link and signs the app link, though a holds no role as
// itself: b may issue the right as the issuer of the app link (holdsPermit).
// On b, the app then holds the finder role and no other, and held neither
// before.
func TestHostAcceptsPrivilegedLinkForHostLocalAction(t *testing.T) {
	a, b := runJoinedPair(t, user.TierMember)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	app := provisionApp(t, b)
	serves := func(role astral.String8) bool {
		return authOf(b).Authorize(ctx, &auth.ServeObjectsAction{Action: auth.NewAction(app), Role: role})
	}
	if serves(auth.RoleFinder) {
		t.Fatal("the app is a finder on b before the request; want refused")
	}

	permit := permitOf(auth.ServeObjectsAction{}.ObjectType(), astral.NewString8(string(auth.RoleFinder)))
	r := user.NewContractRequest(b.Identity(), app, []*auth.Permit{permit})
	requestID := addEntry(t, ctx, swarmStoreOf(t, b), &user.SignedContractRequest{ContractRequest: r, FiledBySig: signAsNode(t, ctx, b, r)})
	answerAsUser(t, a, requestID)
	awaitAppLink(t, requestID, app, swarmStoreOf(t, a), swarmStoreOf(t, b))

	for _, role := range []astral.String8{auth.RoleFinder, auth.RoleIndexer} {
		if got, want := serves(role), role == auth.RoleFinder; got != want {
			t.Errorf("the app serves objects on b as %v: %v; want %v", role, got, want)
		}
	}
}

// permitOf returns a permit for action narrowed by constraints.
//
// why it panics: its callers build a fixture table with no error at hand; an
// error is a broken fixture.
func permitOf(action string, constraints ...astral.Object) *auth.Permit {
	p := &auth.Permit{Action: astral.String8(action)}
	if len(constraints) == 0 {
		return p
	}
	p.Constraints = astral.NewBundle()
	for _, c := range constraints {
		if err := p.Constraints.Append(c); err != nil {
			panic(err)
		}
	}
	return p
}

// TestMemberCannotReadUserKeyByFilingARequest: Member b files a request for
// SeeObjects for an app it hosts. The reactor of Privileged node a, which
// holds SeeObjects, writes nothing for it, and b is still refused
// objects.read of the user's key object on a.
//
// why: the link would name b with delegation 1, and a Privileged link for
// SeeObjects reads every object of a, the user's key included
// (answerContract).
func TestMemberCannotReadUserKeyByFilingARequest(t *testing.T) {
	a, b := runJoinedPair(t, user.TierMember)
	storeA := swarmStoreOf(t, a)
	keyID, err := a.Modules().Find("crypto").(cryptomod.Module).PrivateKeyID(secp256k1.FromIdentity(activeContractOf(a).Issuer))
	if err != nil {
		t.Fatalf("find the user's key on a: %v", err)
	}

	requestID := fileContractRequest(t, b, provisionApp(t, b), auth.SeeObjectsAction{}.ObjectType())
	nodetest.WaitFor(t, "a holds the request of b", func() bool { return storeA.Has(requestID) })
	// why the wait: the request pokes the reactors of a, and an answer would
	// follow within the pass.
	time.Sleep(usersrc.AbsenceWindowForTest)

	if proposalIn(storeA, a.Identity(), requestID) != nil || approvalIn(storeA, a.Identity(), requestID) {
		t.Fatal("a answered the request of the Member b; want it left to the user")
	}
	_, err = readOn(b, a, keyID)
	var rejected *astral.ErrRejected
	if !errors.As(err, &rejected) || rejected.Code != astral.CodeRejected {
		t.Fatalf("b reads the user's key on a: %v; want the query rejected with code %v", err, astral.CodeRejected)
	}
}

// awaitLinkContract waits until storeA and storeB each hold the contract of
// the proposal by proposer for the request requestID.
//
// why the contract: the subject signature ends the flow, and a sync still
// running when the test ends can reach the nodes of the next test.
func awaitLinkContract(t *testing.T, storeA, storeB *swarmstate.Store, proposer *astral.Identity, requestID *astral.ObjectID) {
	t.Helper()
	var p *user.SignedContractProposal
	nodetest.WaitFor(t, "the proposal of the link for "+requestID.String(), func() bool {
		p = proposalIn(storeA, proposer, requestID)
		return p != nil
	})
	nodetest.WaitFor(t, "both nodes hold the contract of "+requestID.String(), func() bool {
		return len(contractsOf(t, storeA, p.Contract)) == 1 && len(contractsOf(t, storeB, p.Contract)) == 1
	})
}

// proposalIn returns the proposal by proposer for the request requestID in
// store, or nil.
func proposalIn(store *swarmstate.Store, proposer *astral.Identity, requestID *astral.ObjectID) (found *user.SignedContractProposal) {
	store.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		p, ok := obj.(*user.SignedContractProposal)
		if ok && p.ProposedBy.IsEqual(proposer) && p.Contract != nil && p.Contract.RequestID != nil && p.Contract.RequestID.IsEqual(requestID) {
			found = p
		}
		return found == nil
	})
	return found
}

// approvalIn reports whether store holds an Approval of the request requestID
// by issuer.
func approvalIn(store *swarmstate.Store, issuer *astral.Identity, requestID *astral.ObjectID) (found bool) {
	store.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		a, ok := obj.(*user.SignedApproval)
		found = ok && a.Issuer.IsEqual(issuer) && a.RequestID != nil && a.RequestID.IsEqual(requestID)
		return !found
	})
	return found
}
