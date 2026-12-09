package nodetest

import (
	"strings"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// AnswerAsUser answers the open join request of joiner at tier in the SwarmState of n as userID,
// with user.answer_request: it approves when approve is set, else declines. It waits until n
// lists the request (user.swarm_requests) and can answer it, and returns the answer n wrote. n
// holds the key of userID, as a node claimed with user.bootstrap does.
//
// why the tier: a joiner may hold an open join request at each tier, and the tier names one.
// why the wait for an answer: n lists a request from its filing, and refuses to approve it
// until its set holds the proposal of the membership and the joiner's signature on it.
func (n *Node) AnswerAsUser(userID, joiner *astral.Identity, tier user.Tier, approve bool) astral.Object {
	n.t.Helper()

	ctx, cancel := astral.NewContext(nil).WithTimeout(Timeout)
	defer cancel()

	var answer astral.Object
	WaitFor(n.t, "an answer to the join request of "+joiner.String(), func() bool {
		id := n.openJoinRequest(ctx, userID, joiner, tier)
		if id == nil {
			return false
		}
		var err error
		answer, err = n.User(userID).AnswerRequest(ctx, id, approve)
		switch {
		case err == nil:
			return true
		case notYetAnswerable(err):
			return false
		}
		n.t.Fatalf("user.answer_request %v on %v: %v", id, n.Identity(), err)
		return false
	})
	return answer
}

// openJoinRequest returns the ID of the open join request of joiner at tier that n lists to
// userID, or nil.
func (n *Node) openJoinRequest(ctx *astral.Context, userID, joiner *astral.Identity, tier user.Tier) (found *astral.ObjectID) {
	err := n.User(userID).SwarmRequests(ctx, func(id *astral.ObjectID, status user.RequestStatus, req astral.Object) {
		r, ok := req.(*user.SignedJoinRequest)
		if ok && !r.IsNil() && status == user.RequestOpen && r.Joiner.IsEqual(joiner) && r.Tier == tier {
			found = id
		}
	})
	if err != nil {
		n.t.Fatalf("user.swarm_requests on %v: %v", n.Identity(), err)
	}
	return found
}

// notYetAnswerable reports whether err is the refusal of an approval that the join request
// cannot take yet.
//
// why the text: a refusal crosses the query as its text alone.
func notYetAnswerable(err error) bool {
	for _, refusal := range []error{usermod.ErrNoJoinProposal, usermod.ErrJoinerNotSigned} {
		if strings.Contains(err.Error(), refusal.Error()) {
			return true
		}
	}
	return false
}
