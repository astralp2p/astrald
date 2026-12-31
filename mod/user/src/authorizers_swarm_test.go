package user

import (
	"bytes"
	"io"
	"sync"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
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
	actions []authapi.Authorizable
}

func (a *recordingAuth) Authorize(_ *astral.Context, object astral.Object) bool {
	action, ok := object.(authapi.Authorizable)
	if !ok {
		return false
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.actions = append(a.actions, action)
	return a.verdict
}

// SignedContracts answers a store that holds no contract.
func (a *recordingAuth) SignedContracts() authmod.ContractQueryBuilder {
	return (&indexAuth{}).SignedContracts()
}

func (a *recordingAuth) recorded() []authapi.Authorizable {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]authapi.Authorizable(nil), a.actions...)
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

// route dispatches one query to one op and returns the router's verdict once the
// op has resolved it.
func route(t *testing.T, fn any, caller *astral.Identity, queryString string, w io.WriteCloser) error {
	t.Helper()

	op, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()

	_, err = op.RouteQuery(ctx, astral.Launch(query.New(caller, caller, queryString, nil)), w)
	return err
}

// swarmModule is claimedModule with what the swarm ops reach before they
// refuse a caller, ready as Run leaves it. Every other field stays the
// zero value, so an op that got past its authorization check panics on a nil
// field — "performs no work" is enforced by construction as well as by the
// byte count.
func swarmModule(t *testing.T, authority authmod.Module, userID *astral.Identity) *Module {
	t.Helper()

	mod := claimedModule(t, userID)
	mod.Deps = Deps{Auth: authority, Dir: &resolvingDir{id: userID}, Apphost: &tokenIssuer{state: user.StateClaimed}, Sys: &tokenIssuer{state: user.StateClaimed}}
	mod.node = &identityNode{id: astral.GenerateIdentity()}
	mod.ready = make(chan struct{})
	close(mod.ready)

	return mod
}

// swarmOp is one row of the swarm authorization surface: the op, a query that
// binds its required arguments, the action it must name, and the nouns the call
// is expected to declare.
//
// wantSubj asserts the action names the node the call targeted. Every row that
// sets it targets the same identity: user.expel resolves its argument through
// resolvingDir, so it arrives at userID.
type swarmOp struct {
	name     string
	op       func(*Module) any
	args     string
	admin    bool
	wantSubj bool
}

func swarmOps() []swarmOp {
	return []swarmOp{
		{name: "user.info", op: func(m *Module) any { return m.OpInfo }},
		{name: "user.list_siblings", op: func(m *Module) any { return m.OpListSiblings }},
		{name: "user.swarm_status", op: func(m *Module) any { return m.OpSwarmStatus }},
		{name: "user.list_expelled", op: func(m *Module) any { return m.OpListExpelled }},
		// note: user.follow_swarmstate reads the set to tell a hosted app from
		// another caller; TestFollowStreamsOnlyTheEntriesAnAppMaySee covers it.
		{name: "user.get_swarm_entry", op: func(m *Module) any { return m.OpGetSwarmEntry }},
		{name: "user.swarm_requests", op: func(m *Module) any { return m.OpSwarmRequests }},

		{name: "user.expel", op: func(m *Module) any { return m.OpExpel }, args: "?identity=anything", admin: true, wantSubj: true},
	}
}

// TestSwarmOpsRefuseCallerWithoutClauses is the coverage measure for the two
// swarm actions: every op in the module must ask before it acts, name the right
// action, and reject when the answer is no.
func TestSwarmOpsRefuseCallerWithoutClauses(t *testing.T) {
	userID := astral.GenerateIdentity()
	caller := astral.GenerateIdentity()

	for _, op := range swarmOps() {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := swarmModule(t, authority, userID)
			w := newRecordingWriter()

			err := route(t, op.op(mod), caller, op.name+op.args, w)

			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), authapi.ErrNotPermitted.Error(); got != want {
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

			action, ok := actions[0].(*user.ExpelNodeAction)
			if !ok {
				t.Fatalf("%s named %q; want %q", op.name, actions[0].ObjectType(), user.ExpelNodeAction{}.ObjectType())
			}

			if op.wantSubj && !action.SubjectID.IsEqual(userID) {
				t.Fatalf("%s declared subject %v; want the resolved target %v", op.name, action.SubjectID, userID)
			}
		})
	}
}

// TestSwarmActionsOfTheUser covers the granted path: the user reads the
// swarm, one entry included, and expels; nobody else expels, this node
// included, since a caller carrying no identity is promoted to it.
func TestSwarmActionsOfTheUser(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := authWalk(t, userID, nodeID)
	ctx := astral.NewContext(nil)

	if !authority.Authorize(ctx, seeSwarmAction(userID)) {
		t.Fatal("the user must see the swarm")
	}
	if !authority.Authorize(ctx, &user.SeeSwarmAction{Check: authapi.NewCheck(userID), EntryID: &astral.ObjectID{}}) {
		t.Fatal("the user must see one entry of the swarm")
	}
	expel := func(actor *astral.Identity) *user.ExpelNodeAction {
		return &user.ExpelNodeAction{Check: authapi.NewCheck(actor), SubjectID: astral.GenerateIdentity()}
	}
	if !authority.Authorize(ctx, expel(userID)) {
		t.Fatal("the user must expel")
	}
	for _, actor := range []*astral.Identity{nodeID, astral.GenerateIdentity(), {}, nil} {
		if authority.Authorize(ctx, expel(actor)) {
			t.Fatalf("%v is not the user and must not expel", actor)
		}
	}
}

// TestSwarmOnUnclaimedNode: with no user, this node alone is a member, so it
// alone sees the swarm, and nobody expels.
func TestSwarmOnUnclaimedNode(t *testing.T) {
	nodeID := astral.GenerateIdentity()
	mod := &Module{node: &identityNode{id: nodeID}, Deps: Deps{Auth: &fixedContracts{}}}
	ctx := astral.NewContext(nil)

	for _, actor := range []*astral.Identity{astral.GenerateIdentity(), nodeID} {
		member := &user.SwarmMemberRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(actor)}}
		if got := handlersAllow(mod, ctx, member); got != actor.IsEqual(nodeID) {
			t.Errorf("%v holds the member role: %v; want %v", actor, got, actor.IsEqual(nodeID))
		}
		if handlersAllow(mod, ctx, &user.ExpelNodeAction{Check: authapi.NewCheck(actor)}) {
			t.Errorf("%v: an unclaimed node has no user to expel", actor)
		}
	}
}

var seeSwarmType = user.SeeSwarmAction{}.ObjectType()

func seeSwarmAction(actor *astral.Identity) *user.SeeSwarmAction {
	return &user.SeeSwarmAction{Check: authapi.NewCheck(actor)}
}

// TestSeeSwarmByMemberRole pins the SeeSwarm row through the real auth walk:
// the user, this node and a member with any role read the swarm as
// themselves; an outsider and an expelled member do not. The index refuses a
// mod.user.see_swarm_action contract, whoever signs it, so its subject does
// not read the swarm.
func TestSeeSwarmByMemberRole(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := authWalk(t, userID, nodeID)
	privileged, trusted := astral.GenerateIdentity(), astral.GenerateIdentity()
	member, outsider, expelled := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, privileged, time.Hour, managerRole)
	seedMember(t, authority, userID, trusted, time.Hour, trustedRole)
	seedMember(t, authority, userID, member, time.Hour)
	seedMember(t, authority, userID, expelled, time.Hour)
	seedMember(t, authority, astral.GenerateIdentity(), outsider, time.Hour, managerRole)
	seedBans(t, mod, sampleSigned(userID, expelled))

	ctx := astral.NewContext(nil)
	for _, c := range []struct {
		caller string
		id     *astral.Identity
		want   bool
	}{
		{"user", userID, true},
		{"this node", nodeID, true},
		{"manager", privileged, true},
		{"trusted member", trusted, true},
		{"member", member, true},
		{"expelled member", expelled, false},
		{"outsider", outsider, false},
	} {
		if got := authority.Authorize(ctx, seeSwarmAction(c.id)); got != c.want {
			t.Errorf("SeeSwarm for %s: authorized %v; want %v", c.caller, got, c.want)
		}
	}
	for name, signer := range map[string]*astral.Identity{"the user": userID, "this node": nodeID, "a manager": privileged, "a trusted member": trusted, "a plain member": member} {
		subject := astral.GenerateIdentity()
		indexClause(t, authority, signer, subject, seeSwarmType, 0)
		if authority.Authorize(ctx, seeSwarmAction(subject)) {
			t.Errorf("the subject of a see_swarm contract %s signed reads the swarm", name)
		}
	}
}

// TestPlainMemberReadsSwarmAndNothingManagerOnly: a member without a power
// role reads the swarm state, and passes no action a manager or trusted member
// holds.
func TestPlainMemberReadsSwarmAndNothingManagerOnly(t *testing.T) {
	userID, nodeID, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := authWalk(t, userID, nodeID)
	seedMember(t, authority, userID, member, time.Hour)
	ctx := astral.NewContext(nil)

	if !authority.Authorize(ctx, seeSwarmAction(member)) {
		t.Fatal("a member must read the swarm state")
	}
	for _, a := range []authapi.Authorizable{
		&user.SwarmManagerRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(member)}},
		&user.SwarmTrustedMemberRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(member)}},
		adoptAction(member, astral.GenerateIdentity(), nil),
		&user.ExpelNodeAction{Check: authapi.NewCheck(member)},
		&user.IntroduceNodeAction{Check: authapi.NewCheck(member)},
		&objectsapi.ReadObjectAction{Check: authapi.NewCheck(member)},
		&objectsapi.SearchObjectAction{Check: authapi.NewCheck(member)},
		&vfsapi.ReadAction{Check: authapi.NewCheck(member), VFSID: astral.GenerateIdentity()},
	} {
		if authority.Authorize(ctx, a) {
			t.Errorf("a member passes %v", a.ObjectType())
		}
	}
}

// TestExpelledMembersContractGrantsNothing: the ban veto, fed from SwarmState,
// refuses an expelled member at every hop of a walk: the member acting as
// itself, and the subject of a contract the member signed under a delegable
// object read from the user. A subject whose chain skips the member keeps its
// grant.
func TestExpelledMembersContractGrantsNothing(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	member, viaMember, direct := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := authWalk(t, userID, nodeID)
	ctx := astral.NewContext(nil)
	read := func(id *astral.Identity) *objectsapi.ReadObjectAction {
		return &objectsapi.ReadObjectAction{Check: authapi.NewCheck(id)}
	}

	seedMember(t, authority, userID, member, time.Hour)
	indexClause(t, authority, userID, member, readObjectType, 1)
	indexClause(t, authority, member, viaMember, readObjectType, 0)
	indexClause(t, authority, userID, direct, readObjectType, 0)
	for name, id := range map[string]*astral.Identity{"the member": member, "its subject": viaMember, "a direct subject": direct} {
		if !authority.Authorize(ctx, read(id)) {
			t.Fatalf("%s lacks the object read before the ban", name)
		}
	}

	seedBans(t, mod, sampleSigned(userID, member))

	if authority.Authorize(ctx, read(member)) {
		t.Error("the expelled member reads objects as itself")
	}
	if authority.Authorize(ctx, read(viaMember)) {
		t.Error("a contract the expelled member signed still grants the read")
	}
	if !authority.Authorize(ctx, read(direct)) {
		t.Error("the ban of the member refuses a subject whose chain skips it")
	}
}

// TestMemberRoleBacksResolveEndpoints: with the mod/nodes row
// ByRole[SwarmMemberRole, ResolveEndpointsAction], every holder of the member
// role this module answers resolves endpoints as itself: the user, this node,
// a manager, a trusted member and a plain member. An expelled member, a
// member of another user's swarm and a stranger do not, and the index refuses
// a resolve_endpoints contract, so its subject gets nothing.
func TestMemberRoleBacksResolveEndpoints(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := authWalk(t, userID, nodeID)
	authority.Add(authmod.ByRole[*user.SwarmMemberRole, *nodes.ResolveEndpointsAction]())
	manager, trusted, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	expelled, outsider := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, manager, time.Hour, managerRole)
	seedMember(t, authority, userID, trusted, time.Hour, trustedRole)
	seedMember(t, authority, userID, member, time.Hour)
	seedMember(t, authority, userID, expelled, time.Hour)
	seedMember(t, authority, astral.GenerateIdentity(), outsider, time.Hour, managerRole)
	seedBans(t, mod, sampleSigned(userID, expelled))

	ctx := astral.NewContext(nil)
	resolve := func(id *astral.Identity) *nodes.ResolveEndpointsAction {
		return &nodes.ResolveEndpointsAction{Check: authapi.NewCheck(id)}
	}
	for _, c := range []struct {
		name string
		id   *astral.Identity
		want bool
	}{
		{"the user", userID, true},
		{"this node", nodeID, true},
		{"a manager", manager, true},
		{"a trusted member", trusted, true},
		{"a member", member, true},
		{"an expelled member", expelled, false},
		{"a manager of another user's swarm", outsider, false},
		{"a stranger", astral.GenerateIdentity(), false},
	} {
		if got := authority.Authorize(ctx, resolve(c.id)); got != c.want {
			t.Errorf("%s resolves endpoints: %v; want %v", c.name, got, c.want)
		}
	}

	for name, signer := range map[string]*astral.Identity{"the user": userID, "this node": nodeID, "a member": member} {
		subject := astral.GenerateIdentity()
		indexClause(t, authority, signer, subject, nodes.ResolveEndpointsAction{}.ObjectType(), 0)
		if authority.Authorize(ctx, resolve(subject)) {
			t.Errorf("the subject of a resolve_endpoints contract %s signed resolves endpoints", name)
		}
	}
}

// TestManageMnemonicIsTheLocalUser: the user manages the mnemonic on a query
// that originates on this node, and not from a link or an unmarked context;
// this node and a manager do not, and neither does the subject of a
// manage_mnemonic contract the user signs.
func TestManageMnemonicIsTheLocalUser(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := authWalk(t, userID, nodeID)
	manager := astral.GenerateIdentity()
	seedMember(t, authority, userID, manager, time.Hour, managerRole)
	query := func(origin string) *astral.Context { return authmod.WithQueryOrigin(astral.NewContext(nil), origin) }
	mnemonic := func(id *astral.Identity) *user.ManageMnemonicAction {
		return &user.ManageMnemonicAction{Check: authapi.NewCheck(id)}
	}

	for _, c := range []struct {
		name  string
		actor *astral.Identity
		ctx   *astral.Context
		want  bool
	}{
		{"the user, local origin", userID, query(astral.OriginLocal), true},
		{"the user, network origin", userID, query(astral.OriginNetwork), false},
		{"the user, unmarked context", userID, astral.NewContext(nil), false},
		{"this node, local origin", nodeID, query(astral.OriginLocal), false},
		{"a manager, local origin", manager, query(astral.OriginLocal), false},
	} {
		if got := authority.Authorize(c.ctx, mnemonic(c.actor)); got != c.want {
			t.Errorf("%s manages the mnemonic: %v; want %v", c.name, got, c.want)
		}
	}

	subject := astral.GenerateIdentity()
	indexClause(t, authority, userID, subject, user.ManageMnemonicAction{}.ObjectType(), 0)
	if authority.Authorize(query(astral.OriginLocal), mnemonic(subject)) {
		t.Error("the subject of a manage_mnemonic contract the user signed manages the mnemonic")
	}
}
