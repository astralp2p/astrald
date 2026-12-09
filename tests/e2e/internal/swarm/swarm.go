// Package swarm is the Go helper that brings a node into the User's swarm in
// an e2e driver: the counterpart of admit in tests/lib/swarm.py.
//
// A node joins by user.join through the carrier, and the User answers the
// request the carrier files with user.answer_request, so a driver that calls
// JoinAndAnswer waits for both and gets the membership the join answers.
//
// A driver imports it as github.com/astralp2p/astrald/tests/e2e/internal/swarm.
package swarm

import (
	"fmt"
	"strings"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	userclient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/apphost"
	"github.com/astralp2p/astral-go/lib/astrald"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// Window bounds a join and its answer.
//
// why: the join waits for the User's answer, and the answer waits for the
// joiner to sign; a minute is the join scenarios' own deadline.
const Window = 60 * time.Second

// poll is how often the answer looks for a request it can answer.
const poll = 500 * time.Millisecond

// Node is one node of the session view (tests/lib/sessionio.py).
type Node struct {
	Endpoint string `json:"endpoint"`
	Token    string `json:"token"`
	Identity string `json:"identity"`
}

// JoinAndAnswer makes joiner join through carrier at the member tier while the
// User answers on carrier, and returns the membership the join answers.
//
// The joiner calls user.join as itself, so the call needs its node token.
// userToken is the token the answer goes out with: the User's. A refusal of
// the join or of the answer ends both calls and is the error.
//
// why one call for both: a join that failed has nothing for the answer to
// approve, and an answer that was refused leaves the join waiting for a
// membership that never comes. The call that is left would go on polling, and
// could approve the next request the joiner files.
// note: the User answers on the carrier, so a carrier that does not hold the
// User's key refuses the answer at the signing of the membership.
func JoinAndAnswer(ctx *astral.Context, carrier, joiner Node, userToken string) (*auth.SignedContract, error) {
	joinerID, err := astral.ParseIdentity(joiner.Identity)
	if err != nil {
		return nil, fmt.Errorf("joiner %q: %w", joiner.Identity, err)
	}
	ctx, cancel := ctx.WithTimeout(Window)
	defer cancel()

	joins := userclient.New(nil, connect(joiner))
	answers := userclient.New(nil, connect(Node{Endpoint: carrier.Endpoint, Token: userToken}))
	m, err := both(ctx,
		func(ctx *astral.Context) (*auth.SignedContract, error) {
			return joins.Join(ctx, carrier.Identity, user.TierMember)
		},
		func(ctx *astral.Context) error { return answerOpen(ctx, answers, joinerID, user.TierMember) })
	if err != nil {
		return nil, fmt.Errorf("%v joins through %v: %w", joiner.Identity, carrier.Identity, err)
	}
	return m, nil
}

func connect(n Node) *astrald.Client { return astrald.New(apphost.NewRouter(n.Endpoint, n.Token)) }

// both runs join and answer together. It returns what join returns once join
// ends, and the refusal of answer if answer ends with one first. It returns
// after both calls ended.
func both(ctx *astral.Context, join func(*astral.Context) (*auth.SignedContract, error), answer func(*astral.Context) error) (*auth.SignedContract, error) {
	ctx, cancel := ctx.WithCancel()
	defer cancel()

	type joined struct {
		membership *auth.SignedContract
		err        error
	}
	joins, answers := make(chan joined, 1), make(chan error, 1)
	go func() {
		m, err := join(ctx)
		joins <- joined{m, err}
	}()
	go func() { answers <- answer(ctx) }()

	for {
		select {
		case j := <-joins:
			cancel()
			if answers != nil {
				<-answers
			}
			return j.membership, j.err
		case err := <-answers:
			if err != nil {
				cancel()
				<-joins
				return nil, err
			}
			answers = nil
		}
	}
}

// answerOpen approves the open join request of joiner at tier that the node
// key reads, as the user, once the node can take the approval. It returns nil
// after the approval and the node's refusal otherwise.
//
// why the wait: the node lists a request from its filing, and refuses to
// approve it until its set holds the proposal of the membership and the
// joiner's signature on it.
func answerOpen(ctx *astral.Context, key *userclient.Client, joiner *astral.Identity, tier user.Tier) error {
	for {
		found := &openJoin{joiner: joiner, tier: tier}
		if err := key.SwarmRequests(ctx, found.see); err != nil {
			return fmt.Errorf("user.swarm_requests: %w", err)
		}
		if found.id != nil {
			_, err := key.AnswerRequest(ctx, found.id, true)
			if err == nil || !notYet(err) {
				return err
			}
		}
		select {
		case <-time.After(poll):
		case <-ctx.Done():
			return fmt.Errorf("no join request of %v to approve: %w", joiner, ctx.Err())
		}
	}
}

// openJoin picks the open join request of joiner at tier from the requests a
// node lists.
type openJoin struct {
	joiner *astral.Identity
	tier   user.Tier
	id     *astral.ObjectID
}

func (o *openJoin) see(id *astral.ObjectID, status user.RequestStatus, request astral.Object) {
	r, ok := request.(*user.SignedJoinRequest)
	if ok && !r.IsNil() && status == user.RequestOpen && r.Joiner.IsEqual(o.joiner) && r.Tier == o.tier {
		o.id = id
	}
}

// notYet reports whether err is the refusal of an approval that the join
// request cannot take yet.
//
// why the text: a refusal crosses the query as its text alone.
func notYet(err error) bool {
	for _, refusal := range []error{usermod.ErrNoJoinProposal, usermod.ErrJoinerNotSigned} {
		if strings.Contains(err.Error(), refusal.Error()) {
			return true
		}
	}
	return false
}
