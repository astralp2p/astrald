package main

import (
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	apphostcli "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/user"
	userclient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
	"github.com/astralp2p/astrald/tests/e2e/internal/swarmplant"
)

const (
	// appName is the name of the app node2 registers, which finds its request.
	appName = "swarm-answers-diverge"
	// driveTimeout bounds the whole of drive.
	driveTimeout = 120 * time.Second
	// syncWait is how long node1 or node3 may take to hold the request of
	// node2.
	syncWait = 30 * time.Second
)

// drive registers an app on node2, a Member that hosts it, and has the two
// Privileged nodes answer the request that files through
// user.answer_request: node1 approves it, node3 declines it. The request
// holds both answers.
//
// why node2 approves too: the harness turns register_self_approve on, so
// node2 approves its own request and mints the app before the register call
// returns. node1's Approval and node3's Decline follow the result, and the
// scenario claims only that every answer and the one result are in every set.
// why node1 answers through the op: no node approves another host's
// registration on its own.
func drive(path string) error {
	s, err := provider.Load(path)
	if err != nil {
		return err
	}
	host, err := swarmplant.AsNode(s, "node2")
	if err != nil {
		return err
	}
	approver, err := swarmplant.AsNode(s, "node1")
	if err != nil {
		return err
	}
	decliner, err := swarmplant.AsNode(s, "node3")
	if err != nil {
		return err
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(driveTimeout)
	defer cancel()

	// why no VFS: the scenario reads no file of the app.
	noVFS := astral.Bool(false)
	if _, err = apphostcli.New(nil, host.Client).RegisterWith(ctx, &apphost.RegisterRequest{Name: appName, Vfs: &noVFS}); err != nil {
		return fmt.Errorf("register an app on node2: %w", err)
	}
	requestID, err := findRequest(ctx, host)
	if err != nil {
		return err
	}
	if err = awaitHeld(ctx, approver, requestID); err != nil {
		return err
	}
	if _, err = userclient.New(nil, approver.Client).AnswerRequest(ctx, requestID, true, "node"); err != nil {
		return fmt.Errorf("node1 approves the request: %w", err)
	}
	if err = awaitHeld(ctx, decliner, requestID); err != nil {
		return err
	}

	answer, err := userclient.New(nil, decliner.Client).AnswerRequest(ctx, requestID, false, "node")
	if err != nil {
		return fmt.Errorf("node3 declines the request: %w", err)
	}
	declineID, err := astral.ResolveObjectID(answer)
	if err != nil {
		return err
	}
	return printFacts(facts{RequestID: requestID.String(), DeclineID: declineID.String()})
}

// findRequest returns the entry ID of the registration request that host filed
// for appName.
func findRequest(ctx *astral.Context, host *swarmplant.Node) (found *astral.ObjectID, err error) {
	err = userclient.New(nil, host.Client).SwarmRequests(ctx, func(id *astral.ObjectID, _ user.RequestStatus, request astral.Object) {
		r, ok := request.(*apphost.SignedRegisterIdentityRequest)
		if ok && !r.IsNil() && string(r.Name) == appName && r.FiledBy.IsEqual(host.ID) {
			found = id
		}
	})
	if err == nil && found == nil {
		err = fmt.Errorf("node2 holds no registration request named %v", appName)
	}
	return found, err
}

// awaitHeld waits until the set of n holds the entry id.
func awaitHeld(ctx *astral.Context, n *swarmplant.Node, id *astral.ObjectID) error {
	deadline := time.Now().Add(syncWait)
	for time.Now().Before(deadline) {
		held, err := n.Held(ctx, id)
		if err != nil {
			return err
		}
		if held {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("%v holds no request %v within %v", n.ID, id, syncWait)
}
