package apphost_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	apphostclient "github.com/astralp2p/astral-go/api/apphost/client"
	authapi "github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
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

func requestIssued(t *testing.T, n *nodetest.Node, app *astral.Identity, clauses ...*authapi.Clause) (*authapi.SignedContract, error) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	client := apphostclient.New(n.Identity(), core.NewClientAs(n.Node, app))
	return client.RequestContract(ctx, clauses, func(obj astral.Object) {
		t.Errorf("the node sent %v before its answer; want the answer alone", obj)
	})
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

// TestTheHostIssuesAnActionOfAnApp: the node answers client with an undelegable contract of its own, SwarmState holds
// it, and client may take the action while the wiki allows the node. A second call answers the same contract.
func TestTheHostIssuesAnActionOfAnApp(t *testing.T) {
	registerWikiData(t)
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_auto_approve: true\n"})
	n.Bootstrap("")
	client := registerOn(t, n, "k7m2q5x9r3v4n8p1w6c0h2j5t9").Identity
	other := registerOn(t, n, "h3n8v2c6p4w9z1k7m5q2r8t0x3").Identity
	var allowsNode atomic.Bool
	allowsNode.Store(true)
	assignWiki(t, n, func(q wikiQuestion) bool { return allowsNode.Load() && q.Actor == n.Identity().String() })
	if mayTakeWikiData(t, n, client) {
		t.Fatal("client is allowed before it asks")
	}

	link, err := requestIssued(t, n, client, &authapi.Clause{Type: wikiData, Delegation: 3})
	if err != nil {
		t.Fatal(err)
	}
	if !link.Issuer.IsEqual(n.Identity()) || !link.Subject.IsEqual(client) || link.RequestID != nil ||
		len(link.Clauses) != 1 || link.Clauses[0].Delegation != 0 {
		t.Fatalf("answered %v; want an undelegable contract from the node to client", link)
	}
	if err = n.Modules().Find(authmod.ModuleName).(authmod.Module).VerifyContract(link); err != nil {
		t.Fatal(err)
	}
	if _, ok := userOf(n).SwarmGet(mustResolve(t, link)); !ok {
		t.Error("SwarmState does not hold the contract")
	}
	if !mayTakeWikiData(t, n, client) {
		t.Error("client is refused with the contract")
	}
	if mayTakeWikiData(t, n, other) {
		t.Error("an app without a contract is allowed")
	}

	again, err := requestIssued(t, n, client, &authapi.Clause{Type: wikiData})
	if err != nil {
		t.Fatal(err)
	}
	if !mustResolve(t, again).IsEqual(mustResolve(t, link)) {
		t.Errorf("a second call answered %v; want the same contract", again)
	}

	allowsNode.Store(false)
	if mayTakeWikiData(t, n, client) {
		t.Error("client is allowed though the wiki refuses the node")
	}
}

// TestAnIssuedContractCountsOnAnotherNode: wiki2 and stranger run on node2, which issues them the data of G1 and of G2.
// node1 learns both contracts through SwarmState, and the wiki on node1, which shares G1 with node2, judges the group.
func TestAnIssuedContractCountsOnAnotherNode(t *testing.T) {
	registerWikiData(t)
	node1 := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	userID := node1.Bootstrap("").Identity
	node2 := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_auto_approve: true\n"})
	node1.AddEndpoint(node2)
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	if _, err := node1.User(userID).Adopt(ctx, node2.Identity().String(), ""); err != nil {
		t.Fatalf("adopt node2: %v", err)
	}
	wiki2 := registerOn(t, node2, "k7m2q5x9r3v4n8p1w6c0h2j5t9").Identity
	stranger := registerOn(t, node2, "h3n8v2c6p4w9z1k7m5q2r8t0x3").Identity
	assignWiki(t, node1, func(q wikiQuestion) bool {
		return q.Actor == node2.Identity().String() && len(q.Groups) == 1 && q.Groups[0] == "G1"
	})

	for app, group := range map[*astral.Identity]string{wiki2: "G1", stranger: "G2"} {
		link, err := requestIssued(t, node2, app, forGroup(t, group))
		if err != nil {
			t.Fatal(err)
		}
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

// TestTheHostBoundsTheContractsItIssues: a call for actions of an app and of the node is refused, and so is a new
// contract past the cap. A contract below the cap is still answered.
func TestTheHostBoundsTheContractsItIssues(t *testing.T) {
	registerWikiData(t)
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_auto_approve: true\n"})
	n.Bootstrap("")
	client := registerOn(t, n, "k7m2q5x9r3v4n8p1w6c0h2j5t9").Identity

	readObject := &authapi.Clause{Type: astral.String8(objectsapi.ReadObjectAction{}.ObjectType())}
	for _, mixed := range [][]*authapi.Clause{{readObject, {Type: wikiData}}, {{Type: wikiData}, readObject}} {
		if _, err := requestIssued(t, n, client, mixed...); err == nil || !strings.Contains(err.Error(), "separate requests") {
			t.Errorf("a mixed call answered %v; want a refusal", err)
		}
	}

	for i := range 16 {
		if _, err := requestIssued(t, n, client, forGroup(t, fmt.Sprint(i))); err != nil {
			t.Fatalf("contract %d: %v", i+1, err)
		}
	}
	if _, err := requestIssued(t, n, client, forGroup(t, "one more")); err == nil || !strings.Contains(err.Error(), "too many issued contracts") {
		t.Errorf("a contract past the cap answered %v; want a refusal", err)
	}
	if _, err := requestIssued(t, n, client, forGroup(t, "3")); err != nil {
		t.Errorf("a live contract is refused at the cap: %v", err)
	}
}
