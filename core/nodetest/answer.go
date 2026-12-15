package nodetest

import (
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// AnswerAsUser answers the open join request of joiner in the SwarmState of n as userID, with
// user.answer_request: it approves when approve is set, else declines. It waits until n lists
// the request (user.swarm_requests) and can answer it, and returns the answer n wrote. n holds
// the key of userID, as a node claimed with user.bootstrap does.
//
// why the wait for an answer: n lists a request from its filing, and refuses to approve it
// until its set holds the proposal of the membership and the joiner's signature on it.
func (n *Node) AnswerAsUser(userID, joiner *astral.Identity, approve bool) astral.Object {
	n.t.Helper()

	ctx, cancel := astral.NewContext(nil).WithTimeout(Timeout)
	defer cancel()

	var answer astral.Object
	WaitFor(n.t, "an answer to the join request of "+joiner.String(), func() bool {
		id := n.openJoinRequest(ctx, userID, joiner)
		if id == nil {
			return false
		}
		var err error
		answer, err = n.User(userID).AnswerRequest(ctx, id, approve)
		switch {
		case err == nil:
			return true
		case usermod.IsNotYetAnswerable(err):
			return false
		}
		n.t.Fatalf("user.answer_request %v on %v: %v", id, n.Identity(), err)
		return false
	})
	return answer
}

// openJoinRequest returns the ID of the open join request of joiner that n lists to userID, or
// nil.
func (n *Node) openJoinRequest(ctx *astral.Context, userID, joiner *astral.Identity) (found *astral.ObjectID) {
	err := n.User(userID).SwarmRequests(ctx, func(id *astral.ObjectID, status user.RequestStatus, req astral.Object) {
		r, ok := req.(*user.SignedJoinRequest)
		if ok && !r.IsNil() && status == user.RequestOpen && r.Joiner.IsEqual(joiner) {
			found = id
		}
	})
	if err != nil {
		n.t.Fatalf("user.swarm_requests on %v: %v", n.Identity(), err)
	}
	return found
}

// AnswerRequestAs answers the request id in the SwarmState of n as caller, with
// user.answer_request: it approves when approve is set, else declines, signed with the key as
// names (user.AnswerAsNode, user.AnswerAsUser, or "" for the kind's own signer). It returns the
// answer n wrote, or the refusal.
func (n *Node) AnswerRequestAs(caller *astral.Identity, id *astral.ObjectID, approve bool, as string) (astral.Object, error) {
	n.t.Helper()

	ctx, cancel := astral.NewContext(nil).WithTimeout(Timeout)
	defer cancel()
	return n.User(caller).AnswerRequestAs(ctx, id, approve, as)
}
