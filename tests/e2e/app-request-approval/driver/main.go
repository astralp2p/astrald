// Command driver is the app of app-request-approval.
//
//	driver serve    a long-lived app on ar2 (started by tests/lib/apps.py)
//
// serve reads its host from APP_NODE_ENDPOINT and APP_NODE_TOKEN and binds its
// handler at APP_HOST_IP, the node's host_ip. It registers an app, serves
// apphost.request_answered, and files four app requests in order:
//
//  1. level user; it waits on the stream for the outcome;
//  2. level manage_swarm; it leaves the stream once it has the entry ID;
//  3. level manage_swarm, open for 30 s; it leaves the stream;
//  4. level user; it leaves the stream, and its handler acks no delivery of
//     this request until the node has registered the handler again (after
//     the restart of the node).
//
// It writes what it sees to the JSON file named by ASTRAL_TESTS_APP_STATE:
// each request's ID and stream outcome, and every callback it served.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	apphostcli "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/apphost"
	"github.com/astralp2p/astral-go/lib/apps"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astral-go/lib/routing"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "serve" {
		fmt.Fprintln(os.Stderr, "usage: driver serve")
		os.Exit(2)
	}
	if err := serve(); err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
}

// request is what the app saw of one of its requests.
type request struct {
	ID          string `json:"id"`
	Left        bool   `json:"left"`              // the app left the stream after the ID
	Answers     int    `json:"answers"`           // answers the stream sent
	Outcome     string `json:"outcome,omitempty"` // the outcome the stream ended with
	Error       string `json:"error,omitempty"`   // the error the call ended with
	FiledAttach int    `json:"filed_attach"`      // Attaches when the request was filed
}

// delivery is one apphost.request_answered call the app served.
type delivery struct {
	Step       string `json:"step"` // the request's step, "?" for an unknown request
	ID         string `json:"id"`
	Outcome    string `json:"outcome"`
	Caller     string `json:"caller"`
	ResultHost string `json:"result_host,omitempty"`
	Verdict    string `json:"verdict,omitempty"`
	Answer     string `json:"answer,omitempty"` // the answer's type
	Acked      bool   `json:"acked"`
	Attach     int    `json:"attach"`
	At         string `json:"at"`
}

// state is what the app reports to the harness.
type state struct {
	mu         sync.Mutex
	path       string
	Identity   string              `json:"identity"`
	Pid        int                 `json:"pid"`
	Attaches   int                 `json:"attaches"` // handler registrations the node completed
	Requests   map[string]*request `json:"requests"`
	Deliveries []delivery          `json:"deliveries"`
	Filed      bool                `json:"filed"` // all four requests filed
	Errors     []string            `json:"errors"`
}

func (s *state) update(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
	raw, _ := json.Marshal(s)
	// why rename: the reader polls the file and must never see half of it
	tmp := s.path + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		os.Rename(tmp, s.path)
	}
}

// stepOf returns the step of the request id, or "?".
func (s *state) stepOf(id *astral.ObjectID) (string, *request) {
	for step, r := range s.Requests {
		if id != nil && r.ID == id.String() {
			return step, r
		}
	}
	return "?", nil
}

// handler serves apphost.request_answered.
type handler struct{ st *state }

// RequestAnswered records the delivery and acks it, except a delivery of
// request 4 before the node registered the handler again.
func (h *handler) RequestAnswered(ctx *astral.Context, q *routing.IncomingQuery) error {
	caller := q.Caller().String()
	return apphostcli.HandleRequestAnswered(ctx, q, func(msg *apphostapi.RequestAnsweredMsg) (err error) {
		h.st.update(func() {
			step, r := h.st.stepOf(msg.RequestID)
			d := delivery{Step: step, Outcome: msg.Outcome.String(), Caller: caller,
				Attach: h.st.Attaches, At: time.Now().UTC().Format(time.RFC3339Nano), Acked: true}
			if msg.RequestID != nil {
				d.ID = msg.RequestID.String()
			}
			if !msg.Result.IsNil() {
				d.ResultHost, d.Verdict = msg.Result.Host.String(), msg.Result.Verdict.String()
			}
			if msg.Answer != nil {
				d.Answer = msg.Answer.ObjectType()
			}
			if step == "4" && r != nil && h.st.Attaches <= r.FiledAttach {
				d.Acked = false
				err = errors.New("not before the node registers the handler again")
			}
			h.st.Deliveries = append(h.st.Deliveries, d)
		})
		return err
	})
}

// ops is the app's own ops: none but the handler's scope.
type ops struct{}

// step is one request the app files.
type step struct {
	name    string
	level   apphostapi.ApproverLevel
	timeout astral.Duration
	stay    bool // wait on the stream for the outcome
}

var steps = []step{
	{name: "1", level: apphostapi.ApproverUser, stay: true},
	{name: "2", level: apphostapi.ApproverManageSwarm},
	{name: "3", level: apphostapi.ApproverManageSwarm, timeout: astral.Duration(30 * time.Second)},
	{name: "4", level: apphostapi.ApproverUser},
}

func serve() error {
	path := os.Getenv("ASTRAL_TESTS_APP_STATE")
	if path == "" {
		return errors.New("ASTRAL_TESTS_APP_STATE is not set")
	}
	endpoint := os.Getenv("APP_NODE_ENDPOINT")
	ctx := astral.NewContext(nil)
	sctx, cancel := ctx.WithCancel()
	defer cancel()
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT)
	go func() { <-sigs; cancel() }()

	st := &state{path: path, Pid: os.Getpid(), Requests: map[string]*request{}, Deliveries: []delivery{}, Errors: []string{}}
	st.update(func() {})

	// why the node's token: apphost.register on a member host waits for a
	// ManageSwarm holder's approval, here ar1's
	token, err := apphostcli.New(nil, astrald.New(apphost.NewRouter(endpoint, os.Getenv("APP_NODE_TOKEN")))).Register(sctx)
	if err != nil {
		return fmt.Errorf("registering: %w", err)
	}
	cli := astrald.New(apphost.NewRouter(endpoint, string(token.Token)))
	st.update(func() { st.Identity = token.Identity.String() })

	attached := make(chan struct{}, 1)
	reg := apps.NewAppRegistrar(sctx, apps.WithClient(apphostcli.New(nil, cli)))
	// why a hook: the registrar reports ready as soon as it binds, before it
	// attaches a handler; a hook runs only after the attach, on every reconnect.
	onAttach := apps.WithRegistrationHook(func(*astral.Context) error {
		st.update(func() { st.Attaches++ })
		select {
		case attached <- struct{}{}:
		default:
		}
		return nil
	})
	// why APP_HOST_IP: the node dials the handler's registered endpoint for
	// every call, and only an address at the node's host_ip reaches the test
	// host from the node's machine
	at := apps.WithHandlerAddress("tcp:" + net.JoinHostPort(os.Getenv("APP_HOST_IP"), "0"))
	app := routing.NewApp(&ops{})
	app.Add("apphost", &handler{st: st})
	served := make(chan error, 1)
	go func() { served <- apps.ServeWith(sctx, app, reg, at, onAttach) }()

	select {
	case <-attached:
	case err := <-served:
		return fmt.Errorf("serving: %w", err)
	case <-sctx.Done():
		return nil
	}

	host := apphostcli.New(nil, cli)
	for _, s := range steps {
		file(sctx, host, st, s)
	}
	st.update(func() { st.Filed = true })

	err = <-served
	if sctx.Err() != nil {
		return nil
	}
	return err
}

// file files the request of step s and records what its stream sends: it
// waits for the outcome when s stays, and otherwise leaves once it has the
// entry ID.
func file(ctx *astral.Context, host *apphostcli.Client, st *state, s step) {
	r := &request{}
	st.update(func() { r.FiledAttach = st.Attaches; st.Requests[s.name] = r })
	callCtx, leave := ctx.WithCancel()
	defer leave()
	res, err := host.RequestApproval(callCtx, s.level, "app-request-approval step "+s.name, s.timeout, []byte("payload "+s.name), func(obj astral.Object) {
		st.update(func() {
			switch o := obj.(type) {
			case *astral.ObjectID:
				r.ID = o.String()
				if !s.stay {
					r.Left = true
					leave()
				}
			default:
				r.Answers++
			}
		})
	})
	st.update(func() {
		switch {
		case res != nil:
			r.Outcome = res.Verdict.String()
		case errors.Is(err, apphostapi.ErrRequestExpired):
			r.Outcome = apphostapi.OutcomeExpired.String()
		case err != nil && !r.Left:
			r.Error = err.Error()
		}
		if r.ID == "" {
			st.Errors = append(st.Errors, fmt.Sprintf("step %v: no entry ID: %v", s.name, err))
		}
	})
}
