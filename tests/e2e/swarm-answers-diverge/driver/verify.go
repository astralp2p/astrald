package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	userclient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
	"github.com/astralp2p/astrald/tests/e2e/internal/swarmplant"
)

const (
	// verifyWait is how long the sets of the nodes may take to converge.
	verifyWait = 90 * time.Second
	// settle is how long the oracle waits after the sets converged, and reads
	// them again: an answer a node writes late still counts.
	settle = 5 * time.Second
)

// world is the nodes of the run by name, their identities, and the user.
type world struct {
	nodes map[string]*swarmplant.Node
	user  *astral.Identity
}

func loadWorld(s *provider.Session) (*world, error) {
	w := &world{nodes: map[string]*swarmplant.Node{}}
	for _, name := range []string{"node1", "node2", "node3"} {
		n, err := swarmplant.AsNode(s, name)
		if err != nil {
			return nil, err
		}
		w.nodes[name] = n
	}
	var userID string
	if err := s.Fact("user_id", &userID); err != nil {
		return nil, err
	}
	var err error
	w.user, err = astral.ParseIdentity(userID)
	return w, err
}

// verify waits until every node holds what the scenario expects, waits for
// settle, and checks again.
func verify(path string) error {
	s, err := provider.Load(path)
	if err != nil {
		return err
	}
	var f facts
	if err = s.Fact(factsKey, &f); err != nil {
		return err
	}
	w, err := loadWorld(s)
	if err != nil {
		return err
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(verifyWait + 2*settle + 30*time.Second)
	defer cancel()

	deadline := time.Now().Add(verifyWait)
	problems := w.problems(ctx, f)
	for len(problems) > 0 && time.Now().Before(deadline) {
		time.Sleep(time.Second)
		problems = w.problems(ctx, f)
	}
	if len(problems) == 0 {
		time.Sleep(settle)
		problems = w.problems(ctx, f)
	}
	if len(problems) > 0 {
		return fmt.Errorf("%v", strings.Join(problems, "\n"))
	}
	fmt.Println("oracle: node1, node2 and node3 each hold the request, the Approval of node1, the Decline of node3 and the one contract of the request")
	return nil
}

// problems returns what each node lacks or holds beyond the expectation.
func (w *world) problems(ctx *astral.Context, f facts) (all []string) {
	for _, name := range []string{"node1", "node2", "node3"} {
		for _, p := range w.problemsOf(ctx, name, f) {
			all = append(all, name+": "+p)
		}
	}
	return all
}

// problemsOf returns what the node name lacks or holds beyond the
// expectation: the request, the Approval of node1 and the Decline of node3,
// one contract of the request from node2, a Membership and a ManageSwarmAction
// contract the user issued to node3, and the status fulfilled.
//
// note: a second Approval by node3 is no problem; see drive.
func (w *world) problemsOf(ctx *astral.Context, name string, f facts) (problems []string) {
	n := w.nodes[name]
	set, err := n.Set(ctx)
	if err != nil {
		return []string{"read the set: " + err.Error()}
	}
	node1, node2, node3 := w.nodes["node1"].ID, w.nodes["node2"].ID, w.nodes["node3"].ID

	r, _ := set[f.RequestID].(*apphost.SignedRegisterIdentityRequest)
	if r.IsNil() || !r.FiledBy.IsEqual(node2) {
		problems = append(problems, "holds no registration request of node2")
	}
	d, _ := set[f.DeclineID].(*user.SignedDecline)
	if d.IsNil() || !d.Issuer.IsEqual(node3) || d.RequestID == nil || d.RequestID.String() != f.RequestID {
		problems = append(problems, "holds no Decline of the request by node3")
	}

	var approved, signed, member, managesSwarm bool
	var contracts int
	swarmplant.Each(set, func(_ string, a *user.SignedApproval) {
		approved = approved || (!a.IsNil() && a.Issuer.IsEqual(node1) && a.RequestID != nil && a.RequestID.String() == f.RequestID)
	})
	swarmplant.Each(set, func(_ string, sc *auth.SignedContract) {
		if sc.IsNil() {
			return
		}
		if sc.RequestID != nil && sc.RequestID.String() == f.RequestID && sc.Issuer.IsEqual(node2) {
			contracts++
			signed = sc.IssuerSig != nil && sc.SubjectSig != nil
		}
		if !sc.Issuer.IsEqual(w.user) || !sc.Subject.IsEqual(node3) {
			return
		}
		member = member || user.IsMembership(sc.Contract)
		if action, ok := user.ManagementOf(sc.Contract); ok && action == (user.ManageSwarmAction{}).ObjectType() {
			managesSwarm = true
		}
	})
	if !approved {
		problems = append(problems, "holds no Approval of the request by node1")
	}
	if contracts != 1 || !signed {
		problems = append(problems, fmt.Sprintf("holds %d signed contracts of the request; want 1", contracts))
	}
	if !member || !managesSwarm {
		problems = append(problems, fmt.Sprintf("holds of node3 a Membership %v and a ManageSwarmAction contract %v; want both", member, managesSwarm))
	}

	if status, err := statusOf(ctx, n, f.RequestID); err != nil || status != user.RequestFulfilled {
		problems = append(problems, fmt.Sprintf("reads the status %q, %v; want %q", status, err, user.RequestFulfilled))
	}
	return problems
}

// statusOf returns the status node n reports for the request id.
func statusOf(ctx *astral.Context, n *swarmplant.Node, id string) (status user.RequestStatus, err error) {
	err = userclient.New(nil, n.Client).SwarmRequests(ctx, func(entry *astral.ObjectID, s user.RequestStatus, _ astral.Object) {
		if entry.String() == id {
			status = s
		}
	})
	return status, err
}
