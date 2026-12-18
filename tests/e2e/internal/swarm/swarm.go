// Package swarm is the Go helper that brings a node into the User's swarm in
// an e2e driver: the counterpart of admit in tests/lib/swarm.py.
//
// A node joins by user.join through the carrier, and the User answers the
// request the carrier files with user.answer_request, so a driver that calls
// JoinAndAnswer waits for both and gets the membership the join answers.
//
// AwaitHost waits until a member holds an app's hosted identity contract: the
// counterpart of await_host in tests/lib/swarm.py.
//
// A driver imports it as github.com/astralp2p/astrald/tests/e2e/internal/swarm.
package swarm

import (
	"fmt"
	"slices"
	"strings"
	"time"

	apphostcli "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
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

// JoinAndAnswer makes joiner join through carrier while the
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
	return JoinAndAnswerWith(ctx, carrier, joiner, userToken, "")
}

// JoinAndAnswerWith is JoinAndAnswer for a join that asks for powers, a comma
// list of power words such as "manage_swarm".
func JoinAndAnswerWith(ctx *astral.Context, carrier, joiner Node, userToken, powers string) (*auth.SignedContract, error) {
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
			return joins.Join(ctx, carrier.Identity, powers)
		},
		func(ctx *astral.Context) error { return answerOpen(ctx, answers, joinerID) })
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

// answerOpen approves the open join request of joiner that the node
// key reads, once the node can take the approval, as the issuer of the
// proposal of its membership: the user, or the node itself when it holds
// swarm_manager_role and the join asks for no more than manage_user_data. It
// returns nil after the approval and the node's refusal otherwise.
//
// why the wait: the node lists a request from its filing, and refuses to
// approve it until its set holds the proposal of the membership and the
// joiner's signature on it.
// why both signers: each signer finds only the proposal it issues, so an
// approval as the wrong one is refused as not yet answerable (no proposal), or
// for the node as having no power, and the other signer is tried next.
func answerOpen(ctx *astral.Context, key *userclient.Client, joiner *astral.Identity) error {
	for {
		found := &openJoin{joiner: joiner}
		if err := key.SwarmRequests(ctx, found.see); err != nil {
			return fmt.Errorf("user.swarm_requests: %w", err)
		}
		if found.id != nil {
			for _, as := range []string{"user", "node"} {
				_, err := key.AnswerRequest(ctx, found.id, true, as)
				switch {
				case err == nil:
					return nil
				case as == "node" && strings.Contains(err.Error(), usermod.ErrNoPower.Error()):
					// why: a join for more than manage_user_data is the user's to answer.
				case !usermod.IsNotYetAnswerable(err):
					return err
				}
			}
		}
		select {
		case <-time.After(poll):
		case <-ctx.Done():
			return fmt.Errorf("no join request of %v to approve: %w", joiner, ctx.Err())
		}
	}
}

// openJoin picks the open join request of joiner from the requests a
// node lists.
type openJoin struct {
	joiner *astral.Identity
	id     *astral.ObjectID
}

func (o *openJoin) see(id *astral.ObjectID, status userapi.RequestStatus, request astral.Object) {
	r, ok := request.(*userapi.SignedJoinRequest)
	if ok && !r.IsNil() && status == userapi.RequestOpen && r.Joiner.IsEqual(o.joiner) {
		o.id = id
	}
}

// syncWait bounds AwaitHost.
//
// why: the swarm state sync delivers a hosted identity contract to a member a
// moment after the host indexes it; 30 s is the scenarios' own bound for it.
const syncWait = 30 * time.Second

// hostPoll is how often AwaitHost reads apphost.hosts.
const hostPoll = 250 * time.Millisecond

// AwaitHost waits at most 30 s until apphost.hosts on the node peerAdmin
// reaches names host for app.
//
// why: a member admits a query relayed in an app's name, and answers a
// discovery carried in it, only once it holds the app's hosted identity
// contract. The contract reaches the member by the swarm state sync alone, so a
// call or a reach=swarm follow made right after the registration races the
// sync.
func AwaitHost(ctx *astral.Context, peerAdmin *astrald.Client, app *astral.Identity, host string) error {
	if err := awaitHost(ctx, hostsOf(peerAdmin, app), host, syncWait); err != nil {
		return fmt.Errorf("the hosts of %v: %w", app, err)
	}
	return nil
}

// hostsOf reads the nodes apphost.hosts on admin's node names for app.
func hostsOf(admin *astrald.Client, app *astral.Identity) func(*astral.Context) ([]string, error) {
	return func(ctx *astral.Context) ([]string, error) {
		out, errp := apphostcli.New(nil, admin).Hosts(ctx, app.String())
		var hosts []string
		for h := range out {
			hosts = append(hosts, h.String())
		}
		return hosts, *errp
	}
}

// awaitHost reads hosts until they name host, at most wait.
func awaitHost(ctx *astral.Context, hosts func(*astral.Context) ([]string, error), host string, wait time.Duration) error {
	ctx, cancel := ctx.WithTimeout(wait)
	defer cancel()
	for {
		named, err := hosts(ctx)
		if err == nil && slices.Contains(named, host) {
			return nil
		}
		select {
		case <-time.After(hostPoll):
		case <-ctx.Done():
			return fmt.Errorf("apphost.hosts named %v (err %v), not %v, within %v", named, err, host, wait)
		}
	}
}
