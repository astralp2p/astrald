package user_test

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestHostSignsLinkOnlyAfterPrivilegedContract: Member host b files a
// ContractRequest for an app it hosts, the user approves it on Privileged
// node a, and the reactors of a and of b build the host link a → b. Only then
// does b sign the app link b → app, once: in the set of b, which keeps the
// order b added its entries in, no contract of b that names the request sits
// before the host link, and exactly one sits after it. The host link carries
// the permit delegable one hop, the app link carries it at delegation 0, and
// the app link expires no later than the host link.
func TestHostSignsLinkOnlyAfterPrivilegedContract(t *testing.T) {
	a, b := runJoinedPair(t)
	storeA, storeB := swarmStoreOf(t, a), swarmStoreOf(t, b)

	app := provisionApp(t, b)
	requestID := fileContractRequest(t, b, app, objectsapi.ReadObjectAction{}.ObjectType())
	answerAsUser(t, a, requestID)
	awaitAppLink(t, requestID, app, storeA, storeB)

	// why the wait: a second app link would follow the first by a pass.
	time.Sleep(usersrc.AbsenceWindowForTest)
	var hostLink *auth.SignedContract
	var appLinks []*auth.SignedContract
	storeB.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		if !ok || sc.RequestID == nil || !sc.RequestID.IsEqual(requestID) {
			return true
		}
		switch {
		case sc.Issuer.IsEqual(a.Identity()) && sc.Subject.IsEqual(b.Identity()):
			hostLink = sc
		case sc.Issuer.IsEqual(b.Identity()) && hostLink == nil:
			t.Errorf("b signed %v → %v for the request before the host link", sc.Issuer, sc.Subject)
		case sc.Issuer.IsEqual(b.Identity()):
			appLinks = append(appLinks, sc)
		}
		return true
	})

	if hostLink == nil || len(appLinks) != 1 {
		t.Fatalf("b holds the host link %v and %d app links; want the host link and one app link", hostLink, len(appLinks))
	}
	link := appLinks[0]
	if !link.Subject.IsEqual(app) {
		t.Fatalf("b signed its link to %v; want to the app %v", link.Subject, app)
	}
	if len(hostLink.Clauses) != 1 || hostLink.Clauses[0].Delegation != 1 || len(link.Clauses) != 1 || link.Clauses[0].Delegation != 0 {
		t.Fatalf("the host link permits %v, the app link %v; want one permit at delegation 1 and 0", hostLink.Clauses, link.Clauses)
	}
	if link.ExpiresAt.Time().After(hostLink.ExpiresAt.Time()) {
		t.Errorf("the app link expires at %v, after the host link at %v", link.ExpiresAt, hostLink.ExpiresAt)
	}
}

// TestChainWithoutHostLinkRefused: on Privileged node a, an app of Member host
// b that holds b's link to it alone is refused SeeObjects, since b's Member
// rights head no chain. Once the user approves a request of the app on a, and
// a's host link to b and b's app link, both for that request, are in, a allows
// the app.
func TestChainWithoutHostLinkRefused(t *testing.T) {
	a, b := runJoinedPair(t)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	app := provisionApp(t, b)
	alone := &auth.SignedContract{Contract: &auth.Contract{
		Issuer:    b.Identity(),
		Subject:   app,
		Clauses:   []*auth.Clause{{Type: astral.String8(objectsapi.ReadObjectAction{}.ObjectType())}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}}
	if err := authOf(b).SignContract(ctx, alone); err != nil {
		t.Fatalf("sign the app link as b and the app: %v", err)
	}
	if err := authOf(a).IndexContract(ctx, alone); err != nil {
		t.Fatalf("index the app link on a: %v", err)
	}

	see := &objectsapi.ReadObjectAction{Check: auth.NewCheck(app), ObjectID: &astral.ObjectID{Size: 1}}
	if authOf(a).Authorize(ctx, see) {
		t.Fatal("a allows the app SeeObjects through b's link alone; want a refusal")
	}

	requestID := fileContractRequest(t, b, app, objectsapi.ReadObjectAction{}.ObjectType())
	answerAsUser(t, a, requestID)
	awaitAppLink(t, requestID, app, swarmStoreOf(t, a), swarmStoreOf(t, b))
	if !authOf(a).Authorize(ctx, see) {
		t.Fatal("a refuses the app SeeObjects through a → b → app; want it allowed")
	}
}

// fileContractRequest adds to the set of host a ContractRequest that host
// signs, for app and one permit per action, and returns its ID.
func fileContractRequest(t *testing.T, host *nodetest.Node, app *astral.Identity, actions ...string) *astral.ObjectID {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	permits := make([]*auth.Clause, len(actions))
	for i, action := range actions {
		permits[i] = &auth.Clause{Type: astral.String8(action)}
	}
	r := user.NewContractRequest(host.Identity(), app, permits)
	return addEntry(t, ctx, swarmStoreOf(t, host), &user.SignedContractRequest{ContractRequest: r, FiledBySig: signAsNode(t, ctx, host, r)})
}

// answerAsUser approves the request id with user.answer_request, called as
// the user on keyNode, which holds the user's key, once the set of keyNode
// holds the request.
//
// why the user: a Privileged node answers the request of a Member or a
// Trusted filer only when the user asks it to (answerContract).
func answerAsUser(t *testing.T, keyNode *nodetest.Node, id *astral.ObjectID) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	nodetest.WaitFor(t, "the key node holds the request "+id.String(), func() bool {
		return swarmStoreOf(t, keyNode).Has(id)
	})
	if _, err := keyNode.User(activeContractOf(keyNode).Issuer).AnswerRequest(ctx, id, true, "node"); err != nil {
		t.Fatalf("user.answer_request %v on %v as the user: %v", id, keyNode.Identity(), err)
	}
}

// awaitAppLink waits until every store holds an app link of the request
// requestID: a contract that names it, with app as its subject.
//
// why every store: the app link ends the flow, and a sync still running when
// the test ends can reach the nodes of the next test.
func awaitAppLink(t *testing.T, requestID *astral.ObjectID, app *astral.Identity, stores ...*swarmstate.Store) {
	t.Helper()
	nodetest.WaitFor(t, "every node holds the app link of "+requestID.String(), func() bool {
		for _, store := range stores {
			found := false
			store.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
				sc, ok := obj.(*auth.SignedContract)
				found = ok && sc.RequestID != nil && sc.RequestID.IsEqual(requestID) && sc.Subject.IsEqual(app)
				return !found
			})
			if !found {
				return false
			}
		}
		return true
	})
}
