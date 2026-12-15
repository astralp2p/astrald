package apphost_test

import (
	"errors"
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	apphostclient "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
)

// appClient returns the apphost client of app hosted on n.
func appClient(n *nodetest.Node, app *astral.Identity) *apphostclient.Client {
	return apphostclient.New(n.Identity(), core.NewClientAs(n.Node, app))
}

// answerWhenSynced approves the request id as userID on n once n holds the
// request and the hosted_app contract of its app, and returns the error of
// the last try.
//
// why the retries: n pulls both entries from the host, and the approval
// answers ErrAppNotHosted or an unknown request until it has.
func answerWhenSynced(ctx *astral.Context, n *nodetest.Node, userID *astral.Identity, id *astral.ObjectID) error {
	for {
		_, err := n.User(userID).AnswerRequest(ctx, id, true)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// joinAnswered makes joiner a member of the swarm of keyNode through keyNode,
// which approves the join as the user userID.
func joinAnswered(t *testing.T, ctx *astral.Context, joiner, keyNode *nodetest.Node, userID *astral.Identity) {
	t.Helper()
	joiner.AddEndpoint(keyNode)
	keyNode.AddEndpoint(joiner)
	// why a goroutine: user.join waits until the user answers the join request.
	joined := make(chan error, 1)
	go func() {
		_, err := joiner.User(joiner.Identity()).Join(ctx, keyNode.Identity().String())
		joined <- err
	}()
	keyNode.AnswerAsUser(userID, joiner.Identity(), true)
	if err := <-joined; err != nil {
		t.Fatalf("%v joins %v: %v", joiner.Identity(), keyNode.Identity(), err)
	}
}

// TestUserAnswerOnAnyMemberCompletesAppRequest: an app hosted on b, a plain
// member, files a request of level user. The user approves it on a, the node
// that holds the user key; b writes the result and sends it on the app's
// open stream, and c, a third member, admits it.
func TestUserAnswerOnAnyMemberCompletesAppRequest(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	userID := a.Bootstrap("").Identity
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	c := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	ctx, cancel := astral.NewContext(nil).WithTimeout(2 * nodetest.Timeout)
	defer cancel()
	joinAnswered(t, ctx, b, a, userID)
	joinAnswered(t, ctx, c, a, userID)
	app := registerOn(t, b, "q8w3e5r7t2y4u6i1o9p0a3s5d7").Identity

	var id *astral.ObjectID
	answered := make(chan error, 1)
	res, err := appClient(b, app).RequestApproval(ctx, apphostapi.ApproverUser, "Share the list?", 0, []byte("payload"), func(obj astral.Object) {
		if got, ok := obj.(*astral.ObjectID); ok && id == nil {
			id = got
			go func() { answered <- answerWhenSynced(ctx, a, userID, got) }()
		}
	})
	if id == nil {
		t.Fatalf("apphost.request_approval answered %v, %v and no request ID", res, err)
	}
	if err := <-answered; err != nil {
		t.Fatalf("the user's approval of %v on %v: %v", id, a.Identity(), err)
	}
	if err != nil {
		t.Fatalf("apphost.request_approval answered %v; want the result", err)
	}
	if res.IsNil() || !res.Host.IsEqual(b.Identity()) || !res.RequestID.IsEqual(id) || res.Verdict != apphostapi.CustomApproved {
		t.Fatalf("answered %v; want b's approved result of %v", res, id)
	}

	resID, err := astral.ResolveObjectID(res)
	if err != nil {
		t.Fatalf("resolve the ID of the result: %v", err)
	}
	for _, n := range []*nodetest.Node{a, c} {
		nodetest.WaitFor(t, n.Identity().String()+" admits the result", func() bool {
			_, ok := userOf(n).SwarmGet(resID)
			return ok
		})
	}
}

// TestRequestOutcomeAfterRestart: an app files a request and leaves before
// its outcome; the host restarts, and the user approves the request. The app
// re-attaches with apphost.request_outcome and gets the approval and the
// result, and gets them again on a second call after its ack.
func TestRequestOutcomeAfterRestart(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	userID := n.Bootstrap("").Identity
	app := registerOn(t, n, "z2x4c6v8b1n3m5l7k9j0h2g4f6").Identity

	fileCtx, leave := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	var id *astral.ObjectID
	_, err := appClient(n, app).RequestApproval(fileCtx, apphostapi.ApproverUser, "", 0, []byte("payload"), func(obj astral.Object) {
		if got, ok := obj.(*astral.ObjectID); ok && id == nil {
			id = got
			leave()
		}
	})
	leave()
	if id == nil {
		t.Fatalf("apphost.request_approval answered %v and no request ID", err)
	}

	n.Restart()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	if _, err := n.User(userID).AnswerRequest(ctx, id, true); err != nil {
		t.Fatalf("the user's approval of %v: %v", id, err)
	}

	for _, call := range []string{"first", "second"} {
		var approvals int
		res, err := appClient(n, app).RequestOutcome(ctx, id, func(obj astral.Object) {
			if a, ok := obj.(*user.SignedApproval); ok && a.Issuer.IsEqual(userID) {
				approvals++
			}
		})
		if err != nil || res.IsNil() || !res.RequestID.IsEqual(id) || res.Verdict != apphostapi.CustomApproved {
			t.Fatalf("the %s re-attach answered %v, %v; want the approved result of %v", call, res, err, id)
		}
		if approvals != 1 {
			t.Fatalf("the %s re-attach sent %d approvals of the user; want one", call, approvals)
		}
	}

	other := registerOn(t, n, "r5t7y9u1i3o5p7a9s1d3f5g7h9").Identity
	if _, err := appClient(n, other).RequestOutcome(ctx, id, nil); !errors.Is(err, auth.ErrNotPermitted) {
		t.Fatalf("another app's re-attach answered %v; want %q", err, auth.ErrNotPermitted)
	}
}
