package main

import (
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astrald/tests/e2e/internal/appchain"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
)

// factsKey is the name of the scenario's fact in the session.
const factsKey = "app_chain_moved"

// flowTimeout bounds one run of the story.
const flowTimeout = 5 * time.Minute

// world is the nodes of the scenario: the ManageSwarm node that answers, the
// Member that hosts the app first, the Member it moves to, and the Member
// whose object it reads. user holds the User's power on the approver.
type world struct {
	approver, oldHost, newHost, service provider.Node
	user                                *astrald.Client
}

func loadWorld(s *provider.Session) (*world, error) {
	var w world
	for name, dst := range map[string]*provider.Node{"node1": &w.approver, "node2": &w.oldHost, "node3": &w.newHost, "node4": &w.service} {
		n, err := s.Node(name)
		if err != nil {
			return nil, err
		}
		*dst = n
	}
	token, err := s.UserToken()
	if err != nil {
		return nil, err
	}
	w.user = provider.Connect(w.approver.Endpoint, token)
	return &w, nil
}

// roster is the nodes of w in the order a report lists them.
func (w *world) roster() []appchain.Named {
	return []appchain.Named{{Name: "node1", Node: w.approver}, {Name: "node2", Node: w.oldHost},
		{Name: "node3", Node: w.newHost}, {Name: "node4", Node: w.service}}
}

// result is what one run of the story holds: the steps that held, and the
// IDs the oracle reads the sets by.
type result struct {
	Held           map[string]bool `json:"held"`
	OldRequestID   string          `json:"old_request_id"`
	OldApp         string          `json:"old_app"`
	MovedRequestID string          `json:"moved_request_id"`
	MovedApp       string          `json:"moved_app"`
	BaitID         string          `json:"bait_id"`
}

// chains are the chain of the old app through its first host and the chain of
// the moved app through its new one.
func (r *result) chains(w *world) (old, moved appchain.Chain, err error) {
	if old, err = appchain.NewChain(r.OldRequestID, r.OldApp, w.approver, w.oldHost); err != nil {
		return old, moved, err
	}
	moved, err = appchain.NewChain(r.MovedRequestID, r.MovedApp, w.approver, w.newHost)
	return old, moved, err
}

// flow runs the story once with fresh identities. An app on a Member host
// asks for SeeObjects and reads the object of the service node. The app then
// moves: the new host registers it under its name, which mints a new
// identity, since the key of the old one stays with the old host. The new
// identity is refused the object until its new host files a request for it,
// and the User approves it on the ManageSwarm node.
//
// A step that fails in drive mode is recorded and the flow goes on where it
// can; in verify mode it ends the flow.
func flow(ctx *astral.Context, w *world, checks *provider.Checks) (*result, error) {
	res := &result{Held: checks.Held}
	service, err := w.service.ID()
	if err != nil {
		return res, err
	}
	old, err := appchain.Register(ctx, w.oldHost, factsKey)
	if err != nil {
		return res, err
	}
	bait, err := appchain.StoreBait(ctx, w.service, factsKey+" bait of "+old.ID.String())
	if err != nil {
		return res, err
	}
	res.OldApp, res.BaitID = old.ID.String(), bait.String()

	requestID, err := old.CheckRequest(ctx, w.user, checks, "old_request_answered")
	if err != nil {
		return res, err
	}
	res.OldRequestID = requestID.String()
	if err = old.CheckRead(ctx, checks, "old_read_through_chain", service, bait); err != nil {
		return res, err
	}
	return res, move(ctx, w, checks, res, bait)
}

// move registers the moved app on the new host and has it regain access.
func move(ctx *astral.Context, w *world, checks *provider.Checks, res *result, bait *astral.ObjectID) error {
	service, err := w.service.ID()
	if err != nil {
		return err
	}
	moved, err := appchain.Register(ctx, w.newHost, factsKey)
	if err != nil {
		return err
	}
	res.MovedApp = moved.ID.String()
	if err = checks.Check("moved_is_a_new_identity", res.MovedApp != res.OldApp, "the new host minted %v again", moved.ID); err != nil {
		return err
	}
	if err = moved.AwaitKnownOn(ctx, w.service); err != nil {
		return err
	}
	if err = moved.CheckRefused(ctx, checks, "moved_refused_before_request", service, bait); err != nil {
		return err
	}
	requestID, err := moved.CheckRequest(ctx, w.user, checks, "moved_request_answered")
	if err != nil {
		return err
	}
	res.MovedRequestID = requestID.String()
	if err = checks.Check("moved_request_is_fresh", res.MovedRequestID != res.OldRequestID, "the request of the moved app is the old one: %v", requestID); err != nil {
		return err
	}
	return moved.CheckRead(ctx, checks, "moved_read_through_chain", service, bait)
}
