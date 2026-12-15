package user

import (
	"errors"
	"strings"
)

// ErrInvalidPowers answers a powers argument that is no comma list of power
// words.
var ErrInvalidPowers = errors.New("invalid powers: want manage_swarm or manage_user_data, each once")

// ErrRequestExpired answers SwarmAwait when the request's Timeout passes with
// no result, and an answer to a request whose Timeout has passed.
var ErrRequestExpired = errors.New("request expired")

// ErrInvalidAnswer answers an answer argument that is neither approve nor
// decline.
var ErrInvalidAnswer = errors.New("invalid answer: want approve or decline")

// ErrNotAnswerable answers an answer to a request of a kind no answer action
// is written for.
var ErrNotAnswerable = errors.New("request kind not answerable")

// ErrNoPower answers an answer that auth does not allow the actor.
//
// why the bare words: Control Plane reads "no power" as the refusal of an
// approval.
var ErrNoPower = errors.New("no power")

// ErrAlreadyMember answers user.carry_join for a caller that is a member of
// the swarm and whose membership SwarmState does not hold.
var ErrAlreadyMember = errors.New("caller is already a swarm member")

// ErrNodeAlreadyMember answers user.adopt for a node whose membership in
// force SwarmState holds, and the approval of a join request for such a
// joiner while SwarmState holds no signature of the user on its proposal.
var ErrNodeAlreadyMember = errors.New("node is already a swarm member")

// ErrTooManyJoinRequests answers user.carry_join when a new join request
// would pass a cap on the open join requests the carrier carries.
var ErrTooManyJoinRequests = errors.New("too many open join requests")

// ErrRequestFromFuture answers an answer to a request filed later than now.
var ErrRequestFromFuture = errors.New("request filed in the future")

// ErrNoJoinProposal answers an approval of a join request when SwarmState
// holds no proposal of one of the contracts that answer it: the Membership,
// and the management contract of each power the request asks for.
//
// note: the text and its prefix stay as they were; a refusal crosses the query
// as its text alone, and clients match it.
var ErrNoJoinProposal = errors.New("no proposal of the membership that answers the join request")

// ErrJoinerNotSigned answers an approval of a join request whose joiner has
// not signed the proposal of each of its contracts.
var ErrJoinerNotSigned = errors.New("joiner has not signed its membership")

// IsNotYetAnswerable reports whether err is ErrNoJoinProposal or
// ErrJoinerNotSigned: the refusal of an approval that the join request cannot
// take yet, so the approver retries it.
//
// why the text: a refusal crosses the query as its text alone.
func IsNotYetAnswerable(err error) bool {
	if err == nil {
		return false
	}
	for _, refusal := range []error{ErrNoJoinProposal, ErrJoinerNotSigned} {
		if strings.Contains(err.Error(), refusal.Error()) {
			return true
		}
	}
	return false
}

// ErrExpelSwarmUser answers an expel of the swarm's user, and a request or
// an approval of one.
var ErrExpelSwarmUser = errors.New("cannot expel the swarm user")

// ErrTooManyExpelRequests answers user.file_expel_request when a new expel
// request would pass the cap on the open expel requests this node filed.
var ErrTooManyExpelRequests = errors.New("too many open expel requests")

// ErrCarrierNotMember answers user.join when the carrier's own membership,
// the first object of user.carry_join, is no membership of the carrier that
// both parties signed.
var ErrCarrierNotMember = errors.New("carrier shows no membership of its own")

// ErrMembershipMismatch answers user.join when the carrier proposes or hands
// over a membership other than the one the join asks for, or hands over one
// that is forged or expired.
var ErrMembershipMismatch = errors.New("membership does not match the join")

// ErrNoMembershipHandedOver answers user.join when user.carry_join ends
// without the joiner's membership.
var ErrNoMembershipHandedOver = errors.New("carrier ended the join without a membership")
