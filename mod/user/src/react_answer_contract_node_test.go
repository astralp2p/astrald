package user_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	apphostclient "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/indexing"
	"github.com/astralp2p/astral-go/api/nodes"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	"github.com/astralp2p/astrald/mod/crypto"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestPrivilegedNodeAnswersPrivilegedHostContractRequest: Privileged host b
// files a ContractRequest for an app it hosts. The reactor of Privileged node
// a approves it once the request reaches a: it writes its Approval, its
// proposal of the link a → b, each clause delegable one hop and naming the
// request, and its signature on that link as the issuer. b receives the three
// through sync, signs the link as its subject, and both nodes hold the
// contract.
func TestPrivilegedNodeAnswersPrivilegedHostContractRequest(t *testing.T) {
	a, b := runJoinedPair(t, "manage_swarm")
	storeA, storeB := swarmStoreOf(t, a), swarmStoreOf(t, b)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	app := provisionApp(t, b)
	r := user.NewContractRequest(b.Identity(), app, []*auth.Clause{{Type: astral.String8(objectsapi.ReadObjectAction{}.ObjectType())}})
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
	if len(c.Clauses) != 1 || c.Clauses[0].Type != r.Permits[0].Type || c.Clauses[0].Delegation != 1 {
		t.Fatalf("a proposed the permits %v; want %v delegable one hop", c.Clauses, r.Permits[0].Type)
	}

	// why the contract: the subject signature of b ends the flow, and a sync
	// still running when the test ends can reach the nodes of the next test.
	nodetest.WaitFor(t, "a and b hold the contract of the proposal", func() bool {
		return len(contractsOf(t, storeA, c)) == 1 && len(contractsOf(t, storeB, c)) == 1
	})
}

// TestPrivilegedNodeAnswersChainableActionsOnly: Privileged node a, wired as
// astrald wires it, may approve a ContractRequest of Privileged host b for an
// action a holds through a chain-root role, and for no other clause of the
// table. The reactor of a answers the allowed requests alone, and b builds
// their contracts.
//
// why the allowed requests last: a pass reads the whole set, so the pass that
// answers them has read every refused request.
// why the unscoped discovery is refused: a discovery clause needs a scope
// (auth.ValidateClause). why the scoped one too: the manager role that backs
// discovery is no chain root.
func TestPrivilegedNodeAnswersChainableActionsOnly(t *testing.T) {
	a, b := runJoinedPair(t, "manage_swarm")
	storeA, storeB := swarmStoreOf(t, a), swarmStoreOf(t, b)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	app := provisionApp(t, b)
	discovery := services.DiscoverServiceAction{}.ObjectType()
	scope := &services.DiscoveryScope{Rules: []*services.DiscoveryRule{{Services: []astral.String8{"player"}}}}
	cases := []struct {
		name    string
		clause  *auth.Clause
		answers bool
	}{
		{"unscoped discovery", clauseOf(discovery), false},
		{"store objects", clauseOf(objectsapi.StoreObjectAction{}.ObjectType()), false},
		{"hold objects", clauseOf(apphost.HoldObjectAction{}.ObjectType()), false},
		{"delete objects", clauseOf(objectsapi.DeleteObjectAction{}.ObjectType()), false},
		{"register a handler", clauseOf(apphost.RegisterHandlerAction{}.ObjectType()), false},
		{"resolve endpoints", clauseOf(nodes.ResolveEndpointsAction{}.ObjectType()), false},
		{"approve app registration", clauseOf(apphost.ApproveAppRegistrationAction{}.ObjectType()), false},
		{"approve contract request", clauseOf(user.ApproveContractRequestAction{}.ObjectType()), false},
		{"sudo", clauseOf(shell.SudoAction{}.ObjectType()), false},
		{"register a finder", clauseOf(objectsapi.RegisterFinderAction{}.ObjectType()), false},
		{"register an indexer", clauseOf(indexing.RegisterIndexerAction{}.ObjectType()), false},
		{"the member role", clauseOf(user.SwarmMemberRole{}.ObjectType()), false},
		{"scoped discovery", clauseOf(discovery, scope), false},
		{"read objects", clauseOf(objectsapi.ReadObjectAction{}.ObjectType()), true},
		{"search objects", clauseOf(objectsapi.SearchObjectAction{}.ObjectType()), true},
	}
	ids := make([]*astral.ObjectID, len(cases))
	for i, c := range cases {
		r := user.NewContractRequest(b.Identity(), app, []*auth.Clause{c.clause})
		ids[i] = addEntry(t, ctx, storeB, &user.SignedContractRequest{ContractRequest: r, FiledBySig: signAsNode(t, ctx, b, r)})
		nodetest.WaitFor(t, "a holds the request for "+c.name, func() bool {
			_, ok := storeA.Get(ids[i])
			return ok
		})

		approve := &user.ApproveContractRequestAction{Check: auth.NewCheck(a.Identity()), RequestID: ids[i]}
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

// TestHostLocalActionIsNotApproved: Member host b files a ContractRequest
// for RegisterFinder for an app it hosts. The user's approval on Privileged
// node a answers "no power", since the user's row for it answers for the user
// alone.
func TestHostLocalActionIsNotApproved(t *testing.T) {
	a, b := runJoinedPair(t)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	app := provisionApp(t, b)
	clause := clauseOf(objectsapi.RegisterFinderAction{}.ObjectType())
	r := user.NewContractRequest(b.Identity(), app, []*auth.Clause{clause})
	requestID := addEntry(t, ctx, swarmStoreOf(t, b), &user.SignedContractRequest{ContractRequest: r, FiledBySig: signAsNode(t, ctx, b, r)})
	nodetest.WaitFor(t, "a holds the request", func() bool { return swarmStoreOf(t, a).Has(requestID) })

	if _, err := a.User(activeContractOf(a).Issuer).AnswerRequest(ctx, requestID, true, "node"); err == nil || !strings.Contains(err.Error(), "no power") {
		t.Fatalf("user.answer_request for a RegisterFinder request: %v; want no power", err)
	}
}

// TestMemberHostFilesOnlyWhatAnApproverCanGrant: on Member host b, wired as
// astrald wires it, apphost.request_contract refuses an action no approver can
// grant, names it and files nothing, and files a request for each read the
// user passes on. Once a expels b, nobody may approve such a request, and the
// user and the manager a each decline it. Before that, b may not.
func TestMemberHostFilesOnlyWhatAnApproverCanGrant(t *testing.T) {
	a, b := runJoinedPair(t)
	storeA, storeB, userID := swarmStoreOf(t, a), swarmStoreOf(t, b), activeContractOf(a).Issuer
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	app := provisionApp(t, b)
	client := apphostclient.New(b.Identity(), core.NewClientAs(b.Node, app))
	scope := &services.DiscoveryScope{Rules: []*services.DiscoveryRule{{Services: []astral.String8{"player"}}}}

	for _, clause := range []*auth.Clause{
		clauseOf(user.SeeSwarmAction{}.ObjectType()),
		clauseOf(services.DiscoverServiceAction{}.ObjectType(), scope),
		clauseOf(vfs.WriteAction{}.ObjectType(), app),
	} {
		_, err := client.RequestContract(ctx, []*auth.Clause{clauseOf(readObject), clause}, func(obj astral.Object) {
			t.Errorf("a request for %v sent %v; want nothing filed", clause.Type, obj)
		})
		if err == nil || !strings.Contains(err.Error(), string(clause.Type)+": no approver can grant it") {
			t.Errorf("a request for %v answered %v; want it refused as one no approver can grant", clause.Type, err)
		}
	}

	var id *astral.ObjectID
	for _, clause := range []*auth.Clause{
		clauseOf(objectsapi.SearchObjectAction{}.ObjectType()),
		clauseOf(vfs.ReadAction{}.ObjectType(), app),
		clauseOf(readObject),
	} {
		id = nil
		callCtx, stop := ctx.WithCancel()
		_, err := client.RequestContract(callCtx, []*auth.Clause{clause}, func(obj astral.Object) {
			id, _ = obj.(*astral.ObjectID)
			stop()
		})
		stop()
		if id == nil || !storeB.Has(id) {
			t.Fatalf("a request for %v answered %v and filed %v; want it filed", clause.Type, err, id)
		}
	}
	nodetest.WaitFor(t, "a holds the request", func() bool { return storeA.Has(id) })
	if _, err := b.User(userID).AnswerRequest(ctx, id, false, "node"); err == nil || !strings.Contains(err.Error(), "no power") {
		t.Errorf("the Member b declines the request: %v; want no power", err)
	}

	if _, err := usersOf(a).Expel(ctx, b.Identity()); err != nil {
		t.Fatalf("expel b: %v", err)
	}
	for as, issuer := range map[string]*astral.Identity{"node": a.Identity(), "user": userID} {
		if _, err := a.User(userID).AnswerRequest(ctx, id, true, as); err == nil || !strings.Contains(err.Error(), "no power") {
			t.Errorf("approve as the %v once the filer is expelled: %v; want no power", as, err)
		}
		answer, err := a.User(userID).AnswerRequest(ctx, id, false, as)
		if d, ok := answer.(*user.SignedDecline); err != nil || !ok || !d.Issuer.IsEqual(issuer) {
			t.Errorf("decline as the %v once the filer is expelled: %v, %v; want its Decline", as, answer, err)
		}
	}
}

// TestManagerGrantsWhatTheUserGrants: for every type the node knows, a manager
// can grant a clause of it when the user can, and not otherwise.
//
// why: apphost.request_contract asks what the user can grant and files nothing
// else, so an action only a manager could grant would be refused.
func TestManagerGrantsWhatTheUserGrants(t *testing.T) {
	a := runClaimed(t, "")
	ctx := astral.NewContext(nil)
	var granted []string
	for _, typ := range astral.DefaultBlueprints().OrderedBlueprints() {
		action, ok := astral.New(typ).(auth.Authorizable)
		if _, role := action.(auth.Role); !ok || role {
			continue
		}
		grants := func(issuer *astral.Identity) bool {
			action.SetActor(issuer)
			return authOf(a).AuthorizeIssuer(ctx, action)
		}
		byUser, byManager := grants(activeContractOf(a).Issuer), grants(a.Identity())
		if byUser != byManager {
			t.Errorf("%v: the user grants it %v and a manager %v; want the same", typ, byUser, byManager)
		}
		if byUser {
			granted = append(granted, typ)
		}
	}
	slices.Sort(granted)
	want := []string{readObject, objectsapi.SearchObjectAction{}.ObjectType(), vfs.ReadAction{}.ObjectType()}
	if !slices.Equal(granted, want) {
		t.Errorf("the user grants %v; want %v", granted, want)
	}
}

// clauseOf returns a clause for action narrowed by constraints.
//
// why it panics: its callers build a fixture table with no error at hand; an
// error is a broken fixture.
func clauseOf(action string, constraints ...astral.Object) *auth.Clause {
	p := &auth.Clause{Type: astral.String8(action)}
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
// object reads for an app it hosts. The reactor of Privileged node a, which
// reads objects, writes nothing for it, and b is still refused objects.read
// of the user's key object on a.
//
// why: the link would name b with delegation 1, and a Privileged link for
// object reads reads every object of a, the user's key included
// (answerContract).
func TestMemberCannotReadUserKeyByFilingARequest(t *testing.T) {
	a, b := runJoinedPair(t)
	storeA := swarmStoreOf(t, a)
	keyID, err := a.Modules().Find("crypto").(crypto.Module).PrivateKeyID(secp256k1.FromIdentity(activeContractOf(a).Issuer))
	if err != nil {
		t.Fatalf("find the user's key on a: %v", err)
	}

	requestID := fileContractRequest(t, b, provisionApp(t, b), objectsapi.ReadObjectAction{}.ObjectType())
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
