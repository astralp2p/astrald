package apphost_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apphostclient "github.com/astralp2p/astral-go/api/apphost/client"
	authapi "github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

const wikiAccess = "test.wiki.full_access_action"

// wikiHost is a claimed node with a wiki that decides wikiAccess: it lets the node issue it to client alone, and lets
// the node alone take it.
type wikiHost struct {
	t             *testing.T
	node          *nodetest.Node
	auth          authmod.Module
	ctx           *astral.Context
	client, other *astral.Identity
}

func newWikiHost(t *testing.T) *wikiHost {
	t.Helper()
	// why once: a blueprint stays registered for the life of the process.
	if astral.New(wikiAccess) == nil {
		check := astral.Field{Name: "Check", Spec: &astral.RefSpec{Type: "mod.auth.check"}}
		if _, err := astral.Register(astral.NewBlueprint(wikiAccess, check)); err != nil {
			t.Fatal(err)
		}
	}
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_auto_approve: true\n"})
	n.Bootstrap("")
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	t.Cleanup(cancel)
	h := &wikiHost{
		t: t, node: n, ctx: ctx,
		auth:   n.Modules().Find(authmod.ModuleName).(authmod.Module),
		client: registerOn(t, n, "k7m2q5x9r3v4n8p1w6c0h2j5t9").Identity,
		other:  registerOn(t, n, "h3n8v2c6p4w9z1k7m5q2r8t0x3").Identity,
	}

	wiki := httptest.NewServer(http.HandlerFunc(h.decide))
	t.Cleanup(wiki.Close)
	if err := h.auth.SetAuthorizer(ctx, &authapi.AuthorizerAssignment{Action: wikiAccess, Endpoint: astral.String8(wiki.URL)}); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *wikiHost) decide(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Type   string
		Object struct {
			Issuer, Subject string
			Check           struct{ ActorID string }
			Action          struct {
				Object struct{ Check struct{ ActorID string } }
			}
		}
	}
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		h.t.Errorf("the wiki cannot read the question: %v", err)
	}
	node, o := h.node.Identity().String(), q.Object
	allow := map[string]bool{
		"mod.auth.issue_question":     o.Issuer == node && o.Subject == h.client.String(),
		"mod.auth.constrained_action": o.Action.Object.Check.ActorID == node,
		wikiAccess:                    o.Check.ActorID == node,
	}[q.Type]
	_ = json.NewEncoder(w).Encode(map[string]bool{"allow": allow})
}

func (h *wikiHost) request(app *astral.Identity, clauses ...*authapi.Clause) (*authapi.SignedContract, error) {
	client := apphostclient.New(h.node.Identity(), core.NewClientAs(h.node.Node, app))
	return client.RequestContract(h.ctx, clauses, func(obj astral.Object) {
		h.t.Errorf("the node sent %v before its answer; want the answer alone", obj)
	})
}

func (h *wikiHost) mayAccess(app *astral.Identity) bool {
	h.t.Helper()
	action := astral.New(wikiAccess)
	holder, ok := authapi.ActorOf(action)
	if !ok {
		h.t.Fatalf("%v is not an action", wikiAccess)
	}
	holder.SetActor(app)
	return h.auth.Authorize(h.ctx, action)
}

func constrained(t *testing.T, value string) *authapi.Clause {
	t.Helper()
	b := astral.NewBundle()
	if err := b.Append(astral.NewString8(value)); err != nil {
		t.Fatal(err)
	}
	return &authapi.Clause{Type: wikiAccess, Constraints: b}
}

// TestTheHostIssuesAnActionOfAnApp: the wiki allows the node to issue its action to client. The node answers with an
// undelegable contract of its own, SwarmState holds it, and client may take the action at once. A second call answers
// the same contract. other, which the wiki does not allow, gets nothing.
func TestTheHostIssuesAnActionOfAnApp(t *testing.T) {
	h := newWikiHost(t)
	if h.mayAccess(h.client) {
		t.Fatal("client is allowed before it asks")
	}

	link, err := h.request(h.client, &authapi.Clause{Type: wikiAccess, Delegation: 3})
	if err != nil {
		t.Fatal(err)
	}
	if !link.Issuer.IsEqual(h.node.Identity()) || !link.Subject.IsEqual(h.client) || link.RequestID != nil ||
		len(link.Clauses) != 1 || link.Clauses[0].Delegation != 0 {
		t.Fatalf("answered %v; want an undelegable contract from the node to client", link)
	}
	if err = h.auth.VerifyContract(link); err != nil {
		t.Fatal(err)
	}
	id, err := astral.ResolveObjectID(link)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := h.node.Modules().Find("user").(usermod.Module).SwarmGet(id); !ok {
		t.Error("SwarmState does not hold the contract")
	}
	if !h.mayAccess(h.client) {
		t.Error("client is refused with the contract")
	}

	again, err := h.request(h.client, &authapi.Clause{Type: wikiAccess})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := astral.ResolveObjectID(again); err != nil || !got.IsEqual(id) {
		t.Errorf("a second call answered %v (%v); want the same contract", again, err)
	}

	if _, err = h.request(h.other, &authapi.Clause{Type: wikiAccess}); err == nil || err.Error() != authapi.ErrNotPermitted.Error() {
		t.Errorf("a request the wiki refuses answered %v; want %v", err, authapi.ErrNotPermitted)
	}
	if h.mayAccess(h.other) {
		t.Error("other is allowed without a contract")
	}
}

// TestTheHostBoundsTheContractsItIssues: a call for actions of an app and of the node is refused, and so is a new
// contract past the cap. A contract below the cap is still answered.
func TestTheHostBoundsTheContractsItIssues(t *testing.T) {
	h := newWikiHost(t)

	readObject := &authapi.Clause{Type: astral.String8(objectsapi.ReadObjectAction{}.ObjectType())}
	for _, mixed := range [][]*authapi.Clause{{readObject, {Type: wikiAccess}}, {{Type: wikiAccess}, readObject}} {
		if _, err := h.request(h.client, mixed...); err == nil || !strings.Contains(err.Error(), "separate requests") {
			t.Errorf("a mixed call answered %v; want a refusal", err)
		}
	}

	for i := range 16 {
		if _, err := h.request(h.client, constrained(t, fmt.Sprint(i))); err != nil {
			t.Fatalf("contract %d: %v", i+1, err)
		}
	}
	if _, err := h.request(h.client, constrained(t, "one more")); err == nil || !strings.Contains(err.Error(), "too many issued contracts") {
		t.Errorf("a contract past the cap answered %v; want a refusal", err)
	}
	if _, err := h.request(h.client, constrained(t, "3")); err != nil {
		t.Errorf("a live contract is refused at the cap: %v", err)
	}
}
