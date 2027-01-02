package apphost_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	apphostclient "github.com/astralp2p/astral-go/api/apphost/client"
	authapi "github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// wikiData is an action of a wiki app: exchange the data of a group.
const wikiData = "test.wiki.data_action"

func registerWikiData(t *testing.T) {
	t.Helper()
	// why once: a blueprint stays registered for the life of the process.
	if astral.New(wikiData) != nil {
		return
	}
	check := astral.Field{Name: "Check", Spec: &astral.RefSpec{Type: "mod.auth.check"}}
	if _, err := astral.Register(astral.NewBlueprint(wikiData, check)); err != nil {
		t.Fatal(err)
	}
}

// wikiQuestion is what the node asks a wiki: may Actor take wikiData, under the groups that contracts limit it to.
type wikiQuestion struct {
	Actor  string
	Groups []string
}

// assignWiki makes a wiki that answers by allow the external authority of wikiData on n.
func assignWiki(t *testing.T, n *nodetest.Node, allow func(wikiQuestion) bool) {
	t.Helper()
	type action struct{ Check struct{ ActorID string } }
	wiki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Type   string
			Object struct {
				action
				Action      struct{ Object action }
				Constraints [][]struct{ Object string }
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Errorf("the wiki cannot read the question: %v", err)
		}
		asked := wikiQuestion{Actor: q.Object.Check.ActorID + q.Object.Action.Object.Check.ActorID}
		for _, bundle := range q.Object.Constraints {
			for _, c := range bundle {
				asked.Groups = append(asked.Groups, c.Object)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"allow": allow(asked)})
	}))
	t.Cleanup(wiki.Close)

	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	a := &authapi.AuthorizerAssignment{Action: wikiData, Endpoint: astral.String8(wiki.URL)}
	if err := n.Modules().Find(authmod.ModuleName).(authmod.Module).SetAuthorizer(ctx, a); err != nil {
		t.Fatal(err)
	}
}

func forGroup(t *testing.T, group string) *authapi.Clause {
	t.Helper()
	b := astral.NewBundle()
	if err := b.Append(astral.NewString8(group)); err != nil {
		t.Fatal(err)
	}
	return &authapi.Clause{Type: wikiData, Constraints: b}
}

// mayTakeWikiData asks n as auth.authorize does.
func mayTakeWikiData(t *testing.T, n *nodetest.Node, app *astral.Identity) bool {
	t.Helper()
	action := astral.New(wikiData)
	holder, ok := authapi.ActorOf(action)
	if !ok {
		t.Fatalf("%v is not an action", wikiData)
	}
	holder.SetActor(app)
	return n.Modules().Find(authmod.ModuleName).(authmod.Module).Authorize(astral.NewContext(nil), action)
}

func mustResolve(t *testing.T, obj astral.Object) *astral.ObjectID {
	t.Helper()
	id, err := astral.ResolveObjectID(obj)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// asking is one apphost.request_contract that waits for its answer.
type asking struct {
	id       *astral.ObjectID
	declined chan struct{}
	result   chan error
	link     *authapi.SignedContract
}

// ask calls apphost.request_contract on n as app, and returns once the node sends the ID of the request.
func ask(t *testing.T, n *nodetest.Node, app *astral.Identity, clauses ...*authapi.Clause) *asking {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	t.Cleanup(cancel)
	a := &asking{declined: make(chan struct{}, 1), result: make(chan error, 1)}
	filed := make(chan *astral.ObjectID, 1)
	go func() {
		client := apphostclient.New(n.Identity(), core.NewClientAs(n.Node, app))
		link, err := client.RequestContract(ctx, clauses, func(obj astral.Object) {
			switch e := obj.(type) {
			case *astral.ObjectID:
				filed <- e
			case *userapi.SignedDecline:
				a.declined <- struct{}{}
			}
		})
		a.link = link
		a.result <- err
	}()
	select {
	case a.id = <-filed:
	case err := <-a.result:
		t.Fatalf("the node answered %v, %v before it filed a request", a.link, err)
	}
	return a
}

func (a *asking) wait(t *testing.T) *authapi.SignedContract {
	t.Helper()
	if err := <-a.result; err != nil {
		t.Fatalf("the request ended with %v; want a contract", err)
	}
	return a.link
}

// staysOpen fails when the request gets a contract within a second.
func (a *asking) staysOpen(t *testing.T, why string) {
	t.Helper()
	select {
	case err := <-a.result:
		t.Fatalf("%s: the request ended with %v, %v; want it open", why, a.link, err)
	case <-time.After(time.Second):
	}
}

// answer answers the request id on n with the key that as names.
func answer(n *nodetest.Node, id *astral.ObjectID, approve bool, as string) error {
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	_, err := n.User(n.Identity()).AnswerRequest(ctx, id, approve, as)
	return err
}

// adopted runs a node that a adopts with powers.
func adopted(t *testing.T, a *nodetest.Node, userID *astral.Identity, powers string) *nodetest.Node {
	t.Helper()
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_auto_approve: true\n"})
	a.AddEndpoint(n)
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	if _, err := a.User(userID).Adopt(ctx, n.Identity().String(), powers); err != nil {
		t.Fatalf("adopt a node with the powers %q: %v", powers, err)
	}
	return n
}

// TestAnActionOfAnAppWaitsForAnApproval: a manager node files the request of client and signs nothing by itself, with
// register_auto_approve on too. A decline leaves the request open, and the approval of the node gives client an
// undelegable contract, which a second call answers.
func TestAnActionOfAnAppWaitsForAnApproval(t *testing.T) {
	registerWikiData(t)
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_auto_approve: true\n"})
	userID := n.Bootstrap("").Identity
	client := registerOn(t, n, "k7m2q5x9r3v4n8p1w6c0h2j5t9").Identity
	other := registerOn(t, n, "h3n8v2c6p4w9z1k7m5q2r8t0x3").Identity
	var allowsNode atomic.Bool
	allowsNode.Store(true)
	assignWiki(t, n, func(q wikiQuestion) bool { return allowsNode.Load() && q.Actor == n.Identity().String() })

	request := ask(t, n, client, &authapi.Clause{Type: wikiData, Delegation: 3})
	request.staysOpen(t, "no answer")
	if mayTakeWikiData(t, n, client) {
		t.Fatal("client is allowed before the approval")
	}
	if err := answer(n, request.id, true, "node"); err != nil {
		t.Fatalf("the approval of the node: %v", err)
	}

	link := request.wait(t)
	if !link.Issuer.IsEqual(n.Identity()) || !link.Subject.IsEqual(client) || !link.RequestID.IsEqual(request.id) ||
		len(link.Clauses) != 1 || link.Clauses[0].Delegation != 0 {
		t.Fatalf("answered %v; want an undelegable contract from the node to client for the request", link)
	}
	if err := n.Modules().Find(authmod.ModuleName).(authmod.Module).VerifyContract(link); err != nil {
		t.Fatal(err)
	}
	if !mayTakeWikiData(t, n, client) {
		t.Error("client is refused with the contract")
	}
	if mayTakeWikiData(t, n, other) {
		t.Error("an app without a contract is allowed")
	}

	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	again, err := apphostclient.New(n.Identity(), core.NewClientAs(n.Node, client)).RequestContract(ctx,
		[]*authapi.Clause{{Type: wikiData}}, func(obj astral.Object) { t.Errorf("a second call sent %v; want the contract alone", obj) })
	if err != nil || !mustResolve(t, again).IsEqual(mustResolve(t, link)) {
		t.Errorf("a second call answered %v, %v; want the same contract", again, err)
	}
	allowsNode.Store(false)
	if mayTakeWikiData(t, n, client) {
		t.Error("client is allowed though the wiki refuses the node")
	}

	declined := ask(t, n, other, &authapi.Clause{Type: wikiData})
	if err := answer(n, declined.id, false, "node"); err != nil {
		t.Fatalf("the decline of the node: %v", err)
	}
	<-declined.declined
	declined.staysOpen(t, "declined")
	if _, err := n.User(userID).AnswerRequest(ctx, declined.id, true, "user"); err != nil {
		t.Fatalf("the approval of the user: %v", err)
	}
	if link := declined.wait(t); !link.Issuer.IsEqual(n.Identity()) {
		t.Errorf("the user approved, and the issuer is %v; want the node", link.Issuer)
	}
}

// TestATrustedMemberApprovesForItsApps: node2 is a trusted member and approves for wiki2 and stranger, which run on it.
// node1 learns both contracts through SwarmState, and the wiki on node1, which shares G1 with node2, judges the group.
func TestATrustedMemberApprovesForItsApps(t *testing.T) {
	registerWikiData(t)
	node1 := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	node2 := adopted(t, node1, node1.Bootstrap("").Identity, "manage_user_data")
	wiki2 := registerOn(t, node2, "k7m2q5x9r3v4n8p1w6c0h2j5t9").Identity
	stranger := registerOn(t, node2, "h3n8v2c6p4w9z1k7m5q2r8t0x3").Identity
	assignWiki(t, node1, func(q wikiQuestion) bool {
		return q.Actor == node2.Identity().String() && len(q.Groups) == 1 && q.Groups[0] == "G1"
	})

	for app, group := range map[*astral.Identity]string{wiki2: "G1", stranger: "G2"} {
		request := ask(t, node2, app, forGroup(t, group))
		if err := answer(node2, request.id, true, "node"); err != nil {
			t.Fatalf("the approval of a trusted member: %v", err)
		}
		link := request.wait(t)
		nodetest.WaitFor(t, "node1 learns the contract for "+group, func() bool {
			_, ok := userOf(node1).SwarmGet(mustResolve(t, link))
			return ok
		})
	}

	nodetest.WaitFor(t, "node1 lets wiki2 exchange data", func() bool { return mayTakeWikiData(t, node1, wiki2) })
	if mayTakeWikiData(t, node1, stranger) {
		t.Error("node1 lets an app of another group exchange data")
	}
}

// TestAPlainMemberApprovesNoActionOfAnApp: node2 holds the member role alone, so its answer is refused, and its app
// waits for a manager.
func TestAPlainMemberApprovesNoActionOfAnApp(t *testing.T) {
	registerWikiData(t)
	node1 := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	node2 := adopted(t, node1, node1.Bootstrap("").Identity, "")
	app := registerOn(t, node2, "k7m2q5x9r3v4n8p1w6c0h2j5t9").Identity

	request := ask(t, node2, app, &authapi.Clause{Type: wikiData})
	if err := answer(node2, request.id, true, "node"); err == nil || !strings.Contains(err.Error(), "no power") {
		t.Fatalf("the approval of a plain member answered %v; want no power", err)
	}
	nodetest.WaitFor(t, "node1 learns the request", func() bool {
		_, ok := userOf(node1).SwarmGet(request.id)
		return ok
	})
	request.staysOpen(t, "a manager node holds the request")
	if err := answer(node1, request.id, true, "node"); err != nil {
		t.Fatalf("the approval of a manager: %v", err)
	}
	if link := request.wait(t); !link.Issuer.IsEqual(node2.Identity()) || !link.Subject.IsEqual(app) {
		t.Errorf("answered %v; want a contract from the host to the app", link)
	}
}

// TestContractAutoApproveAnswersForAnActionOfAnApp: with contract_auto_approve on, a manager node approves the request
// of client as itself, with no user.answer_request and no proposal, and client holds the action.
func TestContractAutoApproveAnswersForAnActionOfAnApp(t *testing.T) {
	registerWikiData(t)
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": autoApproveBoth})
	n.Bootstrap("")
	client := registerOn(t, n, "k7m2q5x9r3v4n8p1w6c0h2j5t9").Identity
	assignWiki(t, n, func(q wikiQuestion) bool { return q.Actor == n.Identity().String() })

	_, id := requestWithNoAnswer(t, n, client, []*authapi.Clause{{Type: wikiData}})

	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	if p := proposalFor(t, ctx, n, id); p != nil {
		t.Errorf("the set holds the proposal %v; want an approval alone", p)
	}
	var approvers []*astral.Identity
	err := userOf(n).SwarmEach(ctx, func(_ *astral.ObjectID, obj astral.Object) bool {
		if a, ok := obj.(*userapi.SignedApproval); ok && a.RequestID.IsEqual(id) {
			approvers = append(approvers, a.Issuer)
		}
		return true
	})
	if err != nil || len(approvers) != 1 || !approvers[0].IsEqual(n.Identity()) {
		t.Errorf("approved by %v, %v; want the node alone", approvers, err)
	}
	if !mayTakeWikiData(t, n, client) {
		t.Error("client is refused with the contract")
	}
}

// readAndWikiData is a request for an action of the node and an action of an app.
func readAndWikiData() []*authapi.Clause {
	return []*authapi.Clause{{Type: wikiData}, {Type: astral.String8(objectsapi.ReadObjectAction{}.ObjectType())}}
}

// requireBothGranted fails unless link is the one contract from n to app that carries readAndWikiData undelegable, n
// holds a host link by approver with the read alone, and app may take both actions on n.
func requireBothGranted(t *testing.T, n *nodetest.Node, app *astral.Identity, link *authapi.SignedContract, approver *astral.Identity) {
	t.Helper()
	read := astral.String8(objectsapi.ReadObjectAction{}.ObjectType())
	if !link.Issuer.IsEqual(n.Identity()) || !link.Subject.IsEqual(app) || len(link.Clauses) != 2 ||
		link.Clauses[0].Type != read || link.Clauses[1].Type != wikiData || link.Clauses[0].Delegation+link.Clauses[1].Delegation != 0 {
		t.Fatalf("answered %v; want one undelegable contract from the host to the app with both actions", link)
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	p := proposalFor(t, ctx, n, link.RequestID)
	if p == nil || !p.Contract.Issuer.IsEqual(approver) || !p.Contract.Subject.IsEqual(n.Identity()) ||
		len(p.Contract.Clauses) != 1 || p.Contract.Clauses[0].Type != read {
		t.Fatalf("the set holds the proposal %v; want a link from the approver to the host with the read alone", p)
	}
	if link.ExpiresAt.Time().After(p.Contract.ExpiresAt.Time()) {
		t.Errorf("the contract to the app ends %v, after the host link, which ends %v", link.ExpiresAt, p.Contract.ExpiresAt)
	}
	authority := n.Modules().Find(authmod.ModuleName).(authmod.Module)
	if !authority.Authorize(ctx, &objectsapi.ReadObjectAction{Check: authapi.NewCheck(app), ObjectID: &astral.ObjectID{Size: 1}}) {
		t.Error("the app is refused the read")
	}
	if !mayTakeWikiData(t, n, app) {
		t.Error("the app is refused the action of the wiki")
	}
}

// TestTheUserApprovesAMixedRequest: the host may not approve its own request that asks for an action of the node too.
// The user approves it, and the app gets one contract, which a second call answers.
func TestTheUserApprovesAMixedRequest(t *testing.T) {
	registerWikiData(t)
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_auto_approve: true\n"})
	userID := n.Bootstrap("").Identity
	client := registerOn(t, n, "k7m2q5x9r3v4n8p1w6c0h2j5t9").Identity
	assignWiki(t, n, func(q wikiQuestion) bool { return q.Actor == n.Identity().String() })

	request := ask(t, n, client, readAndWikiData()...)
	if err := answer(n, request.id, true, "node"); err == nil || !strings.Contains(err.Error(), "no power") {
		t.Fatalf("the approval of the host answered %v; want no power", err)
	}
	request.staysOpen(t, "the host was refused")
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	if _, err := n.User(userID).AnswerRequest(ctx, request.id, true, "user"); err != nil {
		t.Fatalf("the approval of the user: %v", err)
	}

	link := request.wait(t)
	requireBothGranted(t, n, client, link, userID)
	again, err := apphostclient.New(n.Identity(), core.NewClientAs(n.Node, client)).RequestContract(ctx, readAndWikiData(),
		func(obj astral.Object) { t.Errorf("a second call sent %v; want the contract alone", obj) })
	if err != nil || !mustResolve(t, again).IsEqual(mustResolve(t, link)) {
		t.Errorf("a second call answered %v, %v; want the same contract", again, err)
	}
}

// TestAManagerApprovesAMixedRequest: node2 is a trusted member, which approves actions of apps alone, so a mixed request
// of its app waits for node1, a manager.
func TestAManagerApprovesAMixedRequest(t *testing.T) {
	registerWikiData(t)
	node1 := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	node2 := adopted(t, node1, node1.Bootstrap("").Identity, "manage_user_data")
	app := registerOn(t, node2, "k7m2q5x9r3v4n8p1w6c0h2j5t9").Identity
	assignWiki(t, node2, func(q wikiQuestion) bool { return q.Actor == node2.Identity().String() })

	request := ask(t, node2, app, readAndWikiData()...)
	if err := answer(node2, request.id, true, "node"); err == nil || !strings.Contains(err.Error(), "no power") {
		t.Fatalf("the approval of a trusted member answered %v; want no power", err)
	}
	nodetest.WaitFor(t, "node1 learns the request", func() bool {
		_, ok := userOf(node1).SwarmGet(request.id)
		return ok
	})
	if err := answer(node1, request.id, true, "node"); err != nil {
		t.Fatalf("the approval of a manager: %v", err)
	}
	link := request.wait(t)
	requireBothGranted(t, node2, app, link, node1.Identity())
	// why: a sync still running when the test ends can reach the nodes of the next test.
	nodetest.WaitFor(t, "node1 learns the contract", func() bool {
		_, ok := userOf(node1).SwarmGet(mustResolve(t, link))
		return ok
	})
}

// TestContractAutoApproveAnswersAMixedRequest: the user's key approves, since the host may not.
func TestContractAutoApproveAnswersAMixedRequest(t *testing.T) {
	registerWikiData(t)
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": autoApproveBoth})
	userID := n.Bootstrap("").Identity
	client := registerOn(t, n, "k7m2q5x9r3v4n8p1w6c0h2j5t9").Identity
	assignWiki(t, n, func(q wikiQuestion) bool { return q.Actor == n.Identity().String() })

	link, _ := requestWithNoAnswer(t, n, client, readAndWikiData())
	requireBothGranted(t, n, client, link, userID)
}

// TestAMixedRequestRefusesARole: an action of an app beside a role files nothing.
func TestAMixedRequestRefusesARole(t *testing.T) {
	registerWikiData(t)
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_auto_approve: true\n"})
	n.Bootstrap("")
	client := registerOn(t, n, "k7m2q5x9r3v4n8p1w6c0h2j5t9").Identity
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	role := &authapi.Clause{Type: astral.String8(userapi.SwarmMemberRole{}.ObjectType())}
	_, err := apphostclient.New(n.Identity(), core.NewClientAs(n.Node, client)).RequestContract(ctx,
		[]*authapi.Clause{{Type: wikiData}, role}, func(obj astral.Object) { t.Errorf("the call sent %v", obj) })
	if err == nil || !strings.Contains(err.Error(), "not requestable") {
		t.Errorf("answered %v; want a refusal of the role", err)
	}
}
