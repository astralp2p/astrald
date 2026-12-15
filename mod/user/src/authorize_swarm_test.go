package user

import (
	"bytes"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/dir"
)

// recordingAuth answers every Authorize call with `verdict` and keeps the actions
// it was asked about.
//
// why: the embedded nil interface satisfies authmod.Module without implementing
// it. Any method other than Authorize panics, which is the assertion that an op's
// refusal path touches nothing else in the auth module.
type recordingAuth struct {
	authmod.Module
	verdict bool

	mu      sync.Mutex
	actions []auth.ActionObject
}

func (a *recordingAuth) Authorize(_ *astral.Context, action auth.ActionObject) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.actions = append(a.actions, action)
	return a.verdict
}

func (a *recordingAuth) recorded() []auth.ActionObject {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]auth.ActionObject(nil), a.actions...)
}

// resolvingDir resolves every name to one identity. user.expel resolves its
// target before authorizing, so the refusal table needs a directory that
// answers; every other method panics.
type resolvingDir struct {
	dir.Module
	id *astral.Identity
}

func (d *resolvingDir) ResolveIdentity(string) (*astral.Identity, error) { return d.id, nil }

// recordingWriter is the caller's end of the connection. Bytes reaching it mean
// the op accepted the query and answered it.
type recordingWriter struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	closed chan struct{}
	once   sync.Once
}

func newRecordingWriter() *recordingWriter { return &recordingWriter{closed: make(chan struct{})} }

func (w *recordingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *recordingWriter) Close() error {
	w.once.Do(func() { close(w.closed) })
	return nil
}

func (w *recordingWriter) written() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Len()
}

// refusal waits for the op to close the connection and returns the text of the
// single error_message it answered.
func (w *recordingWriter) refusal(t *testing.T) string {
	t.Helper()
	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never closed the connection")
	}

	w.mu.Lock()
	answer := &answerWriter{}
	answer.buf.Write(w.buf.Bytes())
	w.mu.Unlock()

	objs := answer.objects(t)
	if len(objs) != 1 || objs[0].ObjectType() != "error_message" {
		t.Fatalf("the op answered %v; want one error_message", objs)
	}
	return objs[0].(astral.Error).Error()
}

// route dispatches one query to one op, writes input to the op when it is set,
// and returns the router's verdict once the op has resolved it.
func route(t *testing.T, fn any, caller *astral.Identity, queryString string, input astral.Object, w io.WriteCloser) error {
	t.Helper()

	op, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()

	requester, err := op.RouteQuery(ctx, astral.Launch(query.New(caller, caller, queryString, nil)), w)
	if err != nil || input == nil {
		return err
	}
	if err := channel.NewSender(requester).Send(input); err != nil {
		t.Fatalf("send input: %v", err)
	}
	return nil
}

// swarmModule is claimedModule with the two dependencies the swarm ops reach
// before they authorize, ready as Run leaves it. Every other field stays the
// zero value, so an op that got past its authorization check panics on a nil
// field — "performs no work" is enforced by construction as well as by the
// byte count.
func swarmModule(t *testing.T, authority authmod.Module, userID *astral.Identity) *Module {
	t.Helper()

	mod := claimedModule(t, userID)
	mod.Deps = Deps{Auth: authority, Dir: &resolvingDir{id: userID}, Apphost: &tokenIssuer{state: user.StateClaimed}, Sys: &tokenIssuer{state: user.StateClaimed}}
	mod.ready = make(chan struct{})
	close(mod.ready)

	return mod
}

// swarmOp is one row of the swarm authorization surface: the op, a query that
// binds its required arguments, the object the caller sends first if any, the
// action it must name, and the nouns the call is expected to declare.
//
// wantSubj asserts the action names the node the call targeted. Every row that
// sets it targets the same identity: user.expel resolves its argument through
// resolvingDir, so it arrives at userID.
type swarmOp struct {
	name     string
	op       func(*Module) any
	args     string
	input    astral.Object
	admin    bool
	wantSubj bool
}

func swarmOps() []swarmOp {
	return []swarmOp{
		{name: "user.info", op: func(m *Module) any { return m.OpInfo }},
		{name: "user.list_siblings", op: func(m *Module) any { return m.OpListSiblings }},
		{name: "user.swarm_status", op: func(m *Module) any { return m.OpSwarmStatus }},
		{name: "user.list_expelled", op: func(m *Module) any { return m.OpListExpelled }},
		{name: "user.read_swarm_state_entry", op: func(m *Module) any { return m.OpReadSwarmStateEntry }},
		{name: "user.follow_swarm_state", op: func(m *Module) any { return m.OpFollowSwarmState }},
		// note: a contract of other parties, which the op does not add, so it
		// reaches its authorization with the set untouched.
		{name: "user.exchange_membership", op: func(m *Module) any { return m.OpExchangeMembership },
			input: contractWith(astral.GenerateIdentity(), astral.GenerateIdentity(), user.MemberAction{}.ObjectType())},
		{name: "user.swarm_requests", op: func(m *Module) any { return m.OpSwarmRequests }},

		{name: "user.expel", op: func(m *Module) any { return m.OpExpel }, args: "?identity=anything", admin: true, wantSubj: true},
	}
}

// TestSwarmOpsRefuseCallerWithoutPermits is the coverage measure for the two
// swarm actions: every op in the module must ask before it acts, name the right
// action, and reject when the answer is no.
func TestSwarmOpsRefuseCallerWithoutPermits(t *testing.T) {
	userID := astral.GenerateIdentity()
	caller := astral.GenerateIdentity()

	for _, op := range swarmOps() {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := swarmModule(t, authority, userID)
			w := newRecordingWriter()

			err := route(t, op.op(mod), caller, op.name+op.args, op.input, w)

			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), auth.ErrNotPermitted.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}

			actions := authority.recorded()
			if len(actions) != 1 {
				t.Fatalf("%s made %d authorization calls; want exactly 1", op.name, len(actions))
			}

			if !actions[0].Actor().IsEqual(caller) {
				t.Fatalf("%s named actor %v; want the caller %v", op.name, actions[0].Actor(), caller)
			}

			if !op.admin {
				if _, ok := actions[0].(*user.SeeSwarmAction); !ok {
					t.Fatalf("%s named %q; want %q", op.name, actions[0].ObjectType(), user.SeeSwarmAction{}.ObjectType())
				}
				return
			}

			action, ok := actions[0].(*user.AdminSwarmAction)
			if !ok {
				t.Fatalf("%s named %q; want %q", op.name, actions[0].ObjectType(), user.AdminSwarmAction{}.ObjectType())
			}

			if op.wantSubj && !action.Subject.IsEqual(userID) {
				t.Fatalf("%s declared subject %v; want the resolved target %v", op.name, action.Subject, userID)
			}
		})
	}
}

// TestAuthorizeSwarmAllowsTheUser covers the granted path: the refusal table
// above would still pass against a handler that refuses unconditionally.
func TestAuthorizeSwarmAllowsTheUser(t *testing.T) {
	userID := astral.GenerateIdentity()
	mod := claimedModule(t, userID)

	if !mod.AuthorizeSeeSwarm(nil, &user.SeeSwarmAction{Action: auth.NewAction(userID)}) {
		t.Fatal("the active contract's issuer must be allowed to see the swarm")
	}

	if !mod.AuthorizeAdminSwarm(nil, &user.AdminSwarmAction{Action: auth.NewAction(userID)}) {
		t.Fatal("the active contract's issuer must be allowed to administer the swarm")
	}
}

func adminSwarmAction(actor *astral.Identity) *user.AdminSwarmAction {
	return &user.AdminSwarmAction{Action: auth.NewAction(actor)}
}

// TestAuthorizeAdminSwarmAllowsUserAndHolders: the user and a
// ManageSwarmAction holder administer the swarm (c9_addnodes); this node does
// not, though it holds ManageSwarmAction, since a caller carrying no identity
// is promoted to it and would expel unauthenticated. A Member, a
// ManageUserDataAction holder, a stranger and a zero or nil actor are
// refused.
func TestAuthorizeAdminSwarmAllowsUserAndHolders(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	swarmManager, dataManager, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, nodeID, time.Hour, user.ManagementActions...)
	seedMember(t, authority, userID, swarmManager, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, dataManager, time.Hour, manageUserDataAction)
	seedMembership(t, authority, userID, member, time.Hour)

	for _, c := range []struct {
		name string
		id   *astral.Identity
		want bool
	}{
		{"the user", userID, true},
		{"a ManageSwarmAction holder", swarmManager, true},
		{"this node, a ManageSwarmAction holder", nodeID, false},
		{"a ManageUserDataAction holder", dataManager, false},
		{"a Member", member, false},
		{"a stranger", astral.GenerateIdentity(), false},
		{"a zero actor", &astral.Identity{}, false},
		{"a nil actor", nil, false},
	} {
		if got := mod.AuthorizeAdminSwarm(nil, adminSwarmAction(c.id)); got != c.want {
			t.Errorf("AdminSwarm for %s: authorized %v; want %v", c.name, got, c.want)
		}
	}
}

// TestAuthorizeSwarmRefusesOnUnclaimedNode holds the precondition the swarm
// rules share: with no active contract there is no swarm, so there is nobody to
// allow, this node included.
func TestAuthorizeSwarmRefusesOnUnclaimedNode(t *testing.T) {
	nodeID := astral.GenerateIdentity()
	mod := &Module{node: &identityNode{id: nodeID}, Deps: Deps{Auth: &recordingAuth{}}}

	for _, actor := range []*astral.Identity{astral.GenerateIdentity(), nodeID} {
		see := &user.SeeSwarmAction{Action: auth.NewAction(actor)}
		if mod.AuthorizeSeeSwarm(nil, see) || mod.AuthorizeMemberSeeSwarm(nil, see) {
			t.Fatalf("%v: an unclaimed node has no swarm to see", actor)
		}

		if mod.AuthorizeAdminSwarm(nil, &user.AdminSwarmAction{Action: auth.NewAction(actor)}) {
			t.Fatalf("%v: an unclaimed node has no swarm to administer", actor)
		}
	}
}

var seeSwarmType = user.SeeSwarmAction{}.ObjectType()

func seeSwarmAction(actor *astral.Identity) *user.SeeSwarmAction {
	return &user.SeeSwarmAction{Action: auth.NewAction(actor)}
}

// TestMemberSeeSwarmNodeLocal pins the SeeSwarm row of the authorizers matrix
// through the real auth walk: every member reads the swarm as itself, and a
// mod.user.see_swarm_action contract that a ManageUserDataAction holder or a
// Member signs gives its subject nothing. The user, this node and a
// ManageSwarmAction holder read the swarm and hand the read on.
//
// note: the outsider holds a Membership and ManageSwarmAction from another
// user, so its cells show that only this swarm's contracts count.
func TestMemberSeeSwarmNodeLocal(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(mod.seeSwarmAuthorizers()...)
	swarmManager, dataManager := astral.GenerateIdentity(), astral.GenerateIdentity()
	member, outsider := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, swarmManager, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, dataManager, time.Hour, manageUserDataAction)
	seedMembership(t, authority, userID, member, time.Hour)
	seedMember(t, authority, astral.GenerateIdentity(), outsider, time.Hour, manageSwarmAction)

	cells := []struct {
		caller            string
		id                *astral.Identity
		asItself, handsOn bool
	}{
		{"ManageSwarmAction holder", swarmManager, true, true},
		{"ManageUserDataAction holder", dataManager, true, false},
		{"Member", member, true, false},
		{"outsider", outsider, false, false},
		{"user", userID, true, true},
		{"this node", nodeID, true, true},
	}

	ctx := astral.NewContext(nil)
	for _, c := range cells {
		subject := astral.GenerateIdentity()
		indexPermit(t, authority, c.id, subject, seeSwarmType, 0)

		if got := authority.Authorize(ctx, seeSwarmAction(c.id)); got != c.asItself {
			t.Errorf("SeeSwarm for %s: authorized %v; want %v", c.caller, got, c.asItself)
		}
		if got := authority.Authorize(ctx, seeSwarmAction(subject)); got != c.handsOn {
			t.Errorf("SeeSwarm for the subject of a contract %s signed: authorized %v; want %v", c.caller, got, c.handsOn)
		}
	}
}

// TestMemberSeeSwarmNotPassedInChain: a sibling that the user made a Member
// hosts an app, and the app holds a host→app contract carrying
// mod.user.see_swarm_action. On this node, a third node to that link, the host
// reads the swarm as itself and the app is refused, though the host's permit
// is delegable. The same link from this node admits its app, so the refusal
// comes from the host's membership clause and not from the contract.
func TestMemberSeeSwarmNotPassedInChain(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(mod.seeSwarmAuthorizers()...)
	host, app, localApp := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMembership(t, authority, userID, host, time.Hour)
	indexPermit(t, authority, host, app, seeSwarmType, 1)
	indexPermit(t, authority, nodeID, localApp, seeSwarmType, 0)
	ctx := astral.NewContext(nil)

	if !authority.Authorize(ctx, seeSwarmAction(host)) {
		t.Fatal("the Member host must read the swarm as itself")
	}
	if authority.Authorize(ctx, seeSwarmAction(app)) {
		t.Fatal("a host→app link from a Member must not let the app read the swarm on a third node")
	}
	if !authority.Authorize(ctx, seeSwarmAction(localApp)) {
		t.Fatal("an app this node hosts must read the swarm through its host→app link")
	}
}

// TestSwarmManagerSeeSwarmClauseRootsChain: a ManageSwarmAction holder heads a
// SeeSwarm chain on this node. Its mod.user.see_swarm_action permit lets its
// subject read the swarm here. A host→app link from a Member host gives the
// app nothing, and a delegable permit from the holder to that host carries
// the read on to the app, so the right comes from the holder's link.
func TestSwarmManagerSeeSwarmClauseRootsChain(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(mod.seeSwarmAuthorizers()...)
	swarmManager, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	host, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, swarmManager, time.Hour, manageSwarmAction)
	seedMembership(t, authority, userID, host, time.Hour)
	indexPermit(t, authority, swarmManager, subject, seeSwarmType, 0)
	indexPermit(t, authority, host, app, seeSwarmType, 0)
	ctx := astral.NewContext(nil)

	if !authority.Authorize(ctx, seeSwarmAction(subject)) {
		t.Fatal("the subject of a ManageSwarmAction holder's permit must read the swarm")
	}
	if authority.Authorize(ctx, seeSwarmAction(app)) {
		t.Fatal("a host→app link from a Member must give the app nothing here")
	}

	indexPermit(t, authority, swarmManager, host, seeSwarmType, 1)

	if !authority.Authorize(ctx, seeSwarmAction(app)) {
		t.Fatal("the app must read the swarm through the holder's link")
	}
}

// TestMemberDataManagerSeeSwarmNodeLocal: a ManageUserDataAction holder and a
// Member read the swarm on this node as themselves, and a delegable
// mod.user.see_swarm_action permit either signs gives its subject nothing.
func TestMemberDataManagerSeeSwarmNodeLocal(t *testing.T) {
	for _, c := range []struct {
		name   string
		powers []string
	}{
		{"ManageUserDataAction holder", []string{manageUserDataAction}},
		{"member", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
			authority, mod := connectWalk(t, userID, nodeID)
			authority.Add(mod.seeSwarmAuthorizers()...)
			signer, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
			seedMember(t, authority, userID, signer, time.Hour, c.powers...)
			indexPermit(t, authority, signer, subject, seeSwarmType, 1)
			ctx := astral.NewContext(nil)

			if !authority.Authorize(ctx, seeSwarmAction(signer)) {
				t.Error("the signer is refused the swarm as itself")
			}
			if authority.Authorize(ctx, seeSwarmAction(subject)) {
				t.Error("the subject reads the swarm through the signer's permit")
			}
		})
	}
}
