package nodetest

import (
	"strings"

	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// AnswerAsUser answers the open join request of joiner in the SwarmState of n as userID,
// with user.answer_request: it approves when approve is set, else declines. It waits until n
// lists the request (user.swarm_requests) and can answer it, and returns the answer n wrote. n
// holds the key of userID, as a node claimed with user.bootstrap does.
//
// why the wait for an answer: n lists a request from its filing, and refuses to approve it
// until its set holds the proposal of the membership and the joiner's signature on it.
// why as the user, then as the node: n carries the join, and the issuer of its proposal is the
// node when n holds the manage_swarm power and the request needs no more than manage_user_data;
// each signer finds only the proposal it issues.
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
		for _, as := range []string{"user", "node"} {
			var err error
			answer, err = n.User(userID).AnswerRequest(ctx, id, approve, as)
			switch {
			case err == nil:
				return true
			case as == "node" && strings.Contains(err.Error(), usermod.ErrNoPower.Error()):
				// why: the node holds the power for a join of no more than manage_user_data alone; a join for
				// more is the user's to answer, and the user's attempt waits for the proposal and the joiner's
				// signature, so the node's refusal of it is the expected one while it waits.
			case !usermod.IsNotYetAnswerable(err):
				n.t.Fatalf("user.answer_request %v as %v on %v: %v", id, as, n.Identity(), err)
			}
		}
		return false
	})
	return answer
}

// openJoinRequest returns the ID of the open join request of joiner that n lists to
// userID, or nil.
func (n *Node) openJoinRequest(ctx *astral.Context, userID, joiner *astral.Identity) (found *astral.ObjectID) {
	err := n.User(userID).SwarmRequests(ctx, func(id *astral.ObjectID, status userapi.RequestStatus, req astral.Object) {
		r, ok := req.(*userapi.SignedJoinRequest)
		if ok && !r.IsNil() && status == userapi.RequestOpen && r.Joiner.IsEqual(joiner) {
			found = id
		}
	})
	if err != nil {
		n.t.Fatalf("user.swarm_requests on %v: %v", n.Identity(), err)
	}
	return found
}
