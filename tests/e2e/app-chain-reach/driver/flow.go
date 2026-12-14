package main

import (
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astrald/tests/e2e/internal/appchain"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
)

// factsKey is the name of the scenario's fact in the session.
const factsKey = "app_chain_reach"

// flowTimeout bounds one run of the story.
const flowTimeout = 5 * time.Minute

// world is the nodes of the scenario: the ManageSwarm node that answers, the
// Member that hosts the app, and the Member whose object the app reads. user
// holds the User's power on the approver.
type world struct {
	approver, host, service provider.Node
	user                    *astrald.Client
}

func loadWorld(s *provider.Session) (*world, error) {
	var w world
	for name, dst := range map[string]*provider.Node{"node1": &w.approver, "node2": &w.host, "node3": &w.service} {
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
	return []appchain.Named{{Name: "node1", Node: w.approver}, {Name: "node2", Node: w.host}, {Name: "node3", Node: w.service}}
}

// result is what one run of the story holds: the steps that held, and the
// IDs the oracle reads the sets by.
type result struct {
	Held      map[string]bool `json:"held"`
	RequestID string          `json:"request_id"`
	App       string          `json:"app"`
	Control   string          `json:"control"`
	BaitID    string          `json:"bait_id"`
}

// chain is the chain of the request the run made.
func (r *result) chain(w *world) (appchain.Chain, error) {
	return appchain.NewChain(r.RequestID, r.App, w.approver, w.host)
}

// flow runs the story once with fresh identities. A Member host registers an
// app and a control app. The service node refuses the app its object, the
// app asks its host for SeeObjects, and once the User approves the request on
// the ManageSwarm node, the service node serves it. The control app, which
// asked for nothing, is still refused. The story then repeats for discovery:
// the service node hides a private provider of its own from both apps, the app
// asks its host for discovery of it, and once the User approves, the app finds
// the provider while the control app still does not.
//
// A step that fails in drive mode is recorded and the flow goes on where it
// can; in verify mode it ends the flow.
func flow(ctx *astral.Context, w *world, checks *provider.Checks) (*result, error) {
	res := &result{Held: checks.Held}
	service, err := w.service.ID()
	if err != nil {
		return res, err
	}
	app, err := appchain.Register(ctx, w.host, factsKey)
	if err != nil {
		return res, err
	}
	control, err := appchain.Register(ctx, w.host, factsKey+"-control")
	if err != nil {
		return res, err
	}
	bait, err := appchain.StoreBait(ctx, w.service, factsKey+" bait of "+app.ID.String())
	if err != nil {
		return res, err
	}
	res.App, res.Control, res.BaitID = app.ID.String(), control.ID.String(), bait.String()

	if err = app.AwaitKnownOn(ctx, w.service); err != nil {
		return res, err
	}
	if err = app.CheckRefused(ctx, checks, "refused_before_request", service, bait); err != nil {
		return res, err
	}
	requestID, err := app.CheckRequest(ctx, w.user, checks, "request_answered")
	if err != nil {
		return res, err
	}
	res.RequestID = requestID.String()
	if err = app.CheckRead(ctx, checks, "read_through_chain", service, bait); err != nil {
		return res, err
	}
	if err = control.AwaitKnownOn(ctx, w.service); err != nil {
		return res, err
	}
	if err = control.CheckRefused(ctx, checks, "control_refused", service, bait); err != nil {
		return res, err
	}
	return res, discover(ctx, w, checks, app, control)
}

// discover judges the discovery half of the story: a private provider on the
// service node is hidden from the apps of the Member host until one of them
// asks its host for discovery of it and the User approves, and the other stays
// blind.
//
// why private: once the host holds a discovery right on the service node, an
// open provider there is shown to each of its apps, the control's included.
// why a service of its own per run: the oracle runs the story again, and a
// binding of the first run may still be closing.
func discover(ctx *astral.Context, w *world, checks *provider.Checks, app, control *appchain.App) error {
	service := factsKey + "-" + app.ID.String()[:8]
	p, stop, err := appchain.Advertise(ctx, w.service, factsKey+"-provider", service)
	if err != nil {
		return err
	}
	defer stop()

	if err = app.CheckDiscoveryHidden(ctx, checks, "discovery_hidden_before_request", service); err != nil {
		return err
	}
	if err = app.CheckDiscoveryRequest(ctx, w.user, checks, "discovery_request_answered", service); err != nil {
		return err
	}
	if err = app.CheckDiscoveryFound(ctx, checks, "discovery_through_chain", service, p.ID); err != nil {
		return err
	}
	return control.CheckDiscoveryHidden(ctx, checks, "discovery_control_hidden", service)
}
