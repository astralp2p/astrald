package apphost

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/user"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

const readObjectType = "mod.objects.read_object_action"

// contractUser is the SwarmState of a claimed node for
// apphost.request_contract. SwarmEach lists the seeded entries, then the
// requests filed through SwarmAdd. SwarmAwait passes progress an Approval of
// a request it lists and returns a link from the host to the app of the
// request that names it. IsSwarmMember answers for members.
//
// note: the embedded nil interface panics on any other method.
type contractUser struct {
	usermod.Module
	owner   *astral.Identity
	host    *astral.Identity
	members []*astral.Identity
	seeded  []astral.Object
	// powers is the management clauses of the host, which the handler
	// newContractHost registers allows it.
	powers []string

	mu        sync.Mutex
	calls     int
	filed     []*userapi.SignedContractRequest
	filedApps []*apphostapi.SignedAppRequest
}

func newContractUser(host *astral.Identity) *contractUser {
	return &contractUser{owner: astral.GenerateIdentity(), host: host}
}

func (u *contractUser) Identity() *astral.Identity { return u.owner }

func (u *contractUser) IsSwarmMember(id *astral.Identity) bool {
	return slices.ContainsFunc(u.members, id.IsEqual)
}

func (u *contractUser) SwarmEach(_ *astral.Context, fn func(*astral.ObjectID, astral.Object) bool) error {
	for _, r := range u.entries() {
		id, err := astral.ResolveObjectID(r)
		if err != nil {
			return err
		}
		if !fn(id, r) {
			return nil
		}
	}
	return nil
}

func (u *contractUser) SwarmAdd(_ *astral.Context, obj astral.Object) (*astral.ObjectID, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.calls++
	switch r := obj.(type) {
	case *userapi.SignedContractRequest:
		u.filed = append(u.filed, r)
	case *apphostapi.SignedAppRequest:
		u.filedApps = append(u.filedApps, r)
	default:
		return nil, astral.NewErrUnexpectedObject(obj)
	}
	return astral.ResolveObjectID(obj)
}

func (u *contractUser) SwarmAwait(_ *astral.Context, id *astral.ObjectID, progress func(astral.Object)) (astral.Object, error) {
	for _, e := range u.entries() {
		r, ok := e.(*userapi.SignedContractRequest)
		if rid, _ := astral.ResolveObjectID(e); ok && rid.IsEqual(id) {
			progress(&userapi.SignedApproval{Approval: &userapi.Approval{Issuer: astral.GenerateIdentity(), RequestID: id}})
			return &authapi.SignedContract{Contract: &authapi.Contract{
				Issuer: u.host, Subject: r.Identity, Clauses: r.Permits, RequestID: id,
			}}, nil
		}
	}
	return nil, errors.New("no such request")
}

// entries returns the seeded entries and the filed requests, in order, and
// counts the read as a call.
func (u *contractUser) entries() []astral.Object {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.calls++
	out := slices.Clone(u.seeded)
	for _, r := range u.filed {
		out = append(out, r)
	}
	for _, r := range u.filedApps {
		out = append(out, r)
	}
	return out
}

// filedRequests returns the requests filed through SwarmAdd.
func (u *contractUser) filedRequests() []*userapi.SignedContractRequest {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.filed)
}

// called reports how many times the op read or wrote SwarmState.
func (u *contractUser) called() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.calls
}

// contractHost is a module on a claimed node self over the real auth index,
// with app hosted on it: self's hosting contract to the app is indexed.
type contractHost struct {
	mod       *Module
	authority *authsrc.Module
	user      *contractUser
	app       *astral.Identity
}

func newContractHost(t *testing.T, self *astral.Identity) *contractHost {
	t.Helper()
	authority, mod := hostingAuthority(t, self)
	mod.Crypto = hostingKeys{}
	u := newContractUser(self)
	mod.User = u
	// why a handler of the test: the user module's handler and the contracts it
	// reads are not under test; the host holds SwarmManagerRole when the test
	// gave it.
	authority.Add(mod.Authorizers()...)
	authority.Add(authmod.Func[*userapi.SwarmManagerRole](func(_ *astral.Context, a authapi.Authorizable) bool {
		return a.Actor().IsEqual(self) && slices.Contains(u.powers, a.ObjectType())
	}))
	// why: the user passes on these reads through the trusted member role, as the
	// user module's rows let it.
	authority.Add(
		authmod.Func[*userapi.SwarmTrustedMemberRole](func(_ *astral.Context, a authapi.Authorizable) bool { return a.Actor().IsEqual(u.owner) }),
		authmod.ByRole[*userapi.SwarmTrustedMemberRole, *objectsapi.ReadObjectAction](),
		authmod.ByRole[*userapi.SwarmTrustedMemberRole, *objectsapi.SearchObjectAction](),
		authmod.ByRole[*userapi.SwarmTrustedMemberRole, *vfs.ReadAction](),
	)
	app := astral.GenerateIdentity()
	indexContract(t, authority, self, app, hostedRoleType)
	return &contractHost{mod: mod, authority: authority, user: u, app: app}
}

// requestContract routes apphost.request_contract from caller, sends clauses
// and eos, and returns every object the op answered once it closed.
func requestContract(t *testing.T, mod *Module, caller *astral.Identity, clauses []*authapi.Clause) []astral.Object {
	t.Helper()
	return requestContractQuery(t, mod, astral.Launch(query.New(caller, caller, "apphost.request_contract", nil)), clauses)
}

// requestContractQuery is requestContract for an already built query.
func requestContractQuery(t *testing.T, mod *Module, q *astral.InFlightQuery, clauses []*authapi.Clause) []astral.Object {
	t.Helper()
	op, err := routing.NewOp(mod.OpRequestContract)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	t.Cleanup(cancel)

	w := newRecordingWriter()
	target, err := op.RouteQuery(ctx, q, w)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	// note: an op that refuses before reading closes its input, so a failed
	// send is not an error; the answer tells what happened.
	s := channel.NewSender(target)
	for _, p := range clauses {
		_ = s.Send(p)
	}
	_ = s.Send(&astral.EOS{})
	awaitClose(t, w)
	return answersOf(t, w)
}

// answersOf decodes every object the op wrote to w.
func answersOf(t *testing.T, w *recordingWriter) (out []astral.Object) {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	r := channel.NewReceiver(bytes.NewReader(w.buf.Bytes()))
	for {
		obj, err := r.Receive()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("decode the answer: %v", err)
		}
		out = append(out, obj)
	}
}

// refusalOf returns the text of the one error_message in answers.
func refusalOf(t *testing.T, answers []astral.Object) string {
	t.Helper()
	if len(answers) != 1 {
		t.Fatalf("the op answered %d objects; want one error_message", len(answers))
	}
	msg, ok := answers[0].(*astral.ErrorMessage)
	if !ok {
		t.Fatalf("the op answered %v; want an error_message", answers[0])
	}
	return msg.Error()
}

// fakeSig is a signature hostingVerifier accepts.
var fakeSig = &crypto.Signature{Scheme: crypto.SchemeASN1, Data: astral.Bytes16("unchecked")}

// indexLink indexes an unexpired issuer→subject contract that carries clauses
// and names requestID, signed with fakeSig.
func indexLink(t *testing.T, authority authmod.Module, issuer, subject *astral.Identity, requestID *astral.ObjectID, clauses ...*authapi.Clause) *authapi.SignedContract {
	t.Helper()
	sc := &authapi.SignedContract{
		Contract: &authapi.Contract{
			Issuer:    issuer,
			Subject:   subject,
			Clauses:   clauses,
			ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
			RequestID: requestID,
		},
		IssuerSig:  fakeSig,
		SubjectSig: fakeSig,
	}
	if err := authority.IndexContract(astral.NewContext(nil), sc); err != nil {
		t.Fatalf("index contract: %v", err)
	}
	return sc
}

// delegable returns a copy of p with Delegation d.
func delegable(p *authapi.Clause, d uint8) *authapi.Clause {
	c := *p
	c.Delegation = astral.Uint8(d)
	return &c
}

// requestIDOf returns a request ID unique to name.
func requestIDOf(t *testing.T, name string) *astral.ObjectID {
	t.Helper()
	return entryID(t, astral.NewString8(name))
}

// checkFiledAndAnswered fails unless the op filed one request for app with
// want and answered its entry ID, an answer and the link that names it.
func checkFiledAndAnswered(t *testing.T, h *contractHost, answers []astral.Object, want []*authapi.Clause) {
	t.Helper()
	filed := h.user.filedRequests()
	if len(filed) != 1 {
		t.Fatalf("filed %d requests; want 1", len(filed))
	}
	r := filed[0]
	if !r.FiledBy.IsEqual(h.mod.node.Identity()) || !r.Identity.IsEqual(h.app) || r.FiledBySig == nil || !r.ValidTimeout() {
		t.Fatalf("filed a request by %v for %v, signed %v; want one this node signs for the app, answerable for an hour",
			r.FiledBy, r.Identity, r.FiledBySig != nil)
	}
	if !holdsClauses(r.Permits, want) || !holdsClauses(want, r.Permits) {
		t.Fatalf("filed %d permits other than the %d asked, at Delegation zero", len(r.Permits), len(want))
	}
	id := entryID(t, r)
	if len(answers) != 3 {
		t.Fatalf("the op answered %d objects; want the request ID, an answer and the link", len(answers))
	}
	if got, ok := answers[0].(*astral.ObjectID); !ok || !got.IsEqual(id) {
		t.Fatalf("the op answered %v first; want the request ID %v", answers[0], id)
	}
	if _, ok := answers[1].(*userapi.SignedApproval); !ok {
		t.Fatalf("the op answered %v second; want the Approval", answers[1])
	}
	if link, ok := answers[2].(*authapi.SignedContract); !ok || !link.RequestID.IsEqual(id) || !link.Subject.IsEqual(h.app) {
		t.Fatalf("the op answered %v last; want the link to the app that names %v", answers[2], id)
	}
}

// TestRequestContractReturnsLiveChainWhenCovering: an active link from the
// host to the app that names a request and holds each clause asked, whose
// parent link from a swarm member names the same request, is answered at
// once and nothing is filed. A link that misses a clause, names no request,
// or has no live parent leaves the op to file a request.
func TestRequestContractReturnsLiveChainWhenCovering(t *testing.T) {
	seeObjects := unconstrainedClauses(readObjectType)[0]
	readVFS := vfsReadClause(astral.GenerateIdentity())
	for name, tc := range map[string]struct {
		parent  bool
		member  bool
		named   bool
		asked   []*authapi.Clause
		covered bool
	}{
		"covering":                     {parent: true, member: true, named: true, asked: []*authapi.Clause{readVFS}, covered: true},
		"a permit the link misses":     {parent: true, member: true, named: true, asked: []*authapi.Clause{vfsReadClause(astral.GenerateIdentity())}},
		"a link that names no request": {parent: true, member: true, asked: []*authapi.Clause{readVFS}},
		"no parent link":               {member: true, named: true, asked: []*authapi.Clause{readVFS}},
		"a parent issuer no member":    {parent: true, named: true, asked: []*authapi.Clause{readVFS}},
	} {
		t.Run(name, func(t *testing.T) {
			self, approver := astral.GenerateIdentity(), astral.GenerateIdentity()
			h := newContractHost(t, self)
			if tc.member {
				h.user.members = []*astral.Identity{approver}
			}
			request := requestIDOf(t, "request")
			if tc.parent {
				indexLink(t, h.authority, approver, self, request, delegable(seeObjects, 1), delegable(readVFS, 1))
			}
			var named *astral.ObjectID
			if tc.named {
				named = request
			}
			link := indexLink(t, h.authority, self, h.app, named, seeObjects, readVFS)

			answers := requestContract(t, h.mod, h.app, tc.asked)

			if !tc.covered {
				checkFiledAndAnswered(t, h, answers, tc.asked)
				return
			}
			if n := len(h.user.filedRequests()); n != 0 {
				t.Fatalf("filed %d requests while a live link covers the permits; want none", n)
			}
			got, ok := answers[0].(*authapi.SignedContract)
			if len(answers) != 1 || !ok || !entryID(t, got).IsEqual(entryID(t, link)) {
				t.Fatalf("the op answered %v; want the live link alone", answers)
			}
		})
	}
}

// TestRequestContractFilesRequestOnce: a call files one request for the app
// with the clauses it asks for at Delegation zero, and answers its entry ID,
// each answer and its result. A repeated call with the same clauses, in
// another order, re-attaches to it. Another app, or other clauses, file a
// request of their own.
func TestRequestContractFilesRequestOnce(t *testing.T) {
	h := newContractHost(t, astral.GenerateIdentity())
	readVFS := vfsReadClause(astral.GenerateIdentity())
	asked := []*authapi.Clause{delegable(readVFS, 2), unconstrainedClauses(readObjectType)[0]}
	want := []*authapi.Clause{readVFS, unconstrainedClauses(readObjectType)[0]}

	first := requestContract(t, h.mod, h.app, asked)
	checkFiledAndAnswered(t, h, first, want)

	again := requestContract(t, h.mod, h.app, []*authapi.Clause{asked[1], asked[0]})
	if n := len(h.user.filedRequests()); n != 1 {
		t.Fatalf("a repeated call filed %d requests in all; want it to re-attach to the first", n)
	}
	if len(again) != 3 {
		t.Fatalf("a repeated call answered %v; want the request ID, an answer and the link", again)
	}
	if id, ok := again[0].(*astral.ObjectID); !ok || !id.IsEqual(first[0].(*astral.ObjectID)) {
		t.Fatalf("a repeated call answered %v first; want the request ID of the first call", again[0])
	}

	other := astral.GenerateIdentity()
	indexContract(t, h.authority, h.mod.node.Identity(), other, hostedRoleType)
	requestContract(t, h.mod, other, asked)
	requestContract(t, h.mod, h.app, want[:1])
	if n := len(h.user.filedRequests()); n != 3 {
		t.Fatalf("another app and other permits filed %d requests in all; want 3", n)
	}
}

// TestRequestContractFilesAgainWhenTheAnsweredChainIsNotLive: a call does
// not re-attach to an open request with the same clauses that already has a
// result, here a link whose approver is no longer a swarm member; it files a
// fresh request, the path that re-issues the chain.
func TestRequestContractFilesAgainWhenTheAnsweredChainIsNotLive(t *testing.T) {
	self, approver := astral.GenerateIdentity(), astral.GenerateIdentity()
	h := newContractHost(t, self)
	asked := unconstrainedClauses(readObjectType)
	answered := openRequestBy(self, h.app, readObjectType, time.Now())
	id := entryID(t, answered)
	indexLink(t, h.authority, approver, self, id, delegable(asked[0], 1))
	link := indexLink(t, h.authority, self, h.app, id, asked...)
	h.user.seeded = []astral.Object{answered, link}

	answers := requestContract(t, h.mod, h.app, asked)

	checkFiledAndAnswered(t, h, answers, asked)
}

// TestRequestContractRefusesInvalidClause: a role, even at Delegation 0, an
// action with constraints it takes not, an invalid clause and an action no
// approver can grant refuse the call before a request is filed.
func TestRequestContractRefusesInvalidClause(t *testing.T) {
	for name, tc := range map[string]struct {
		clause *authapi.Clause
		want   string
	}{
		"a role":                  {unconstrainedClauses(user.SwarmMemberRole{}.ObjectType())[0], "a role is not requestable"},
		"the hosting role":        {unconstrainedClauses(apphostapi.HostedIdentityRole{}.ObjectType())[0], "a role is not requestable"},
		"constrained sudo":        {constrainedClause(shell.SudoAction{}.ObjectType()), "takes no constraints"},
		"constrained hold_object": {constrainedClause(apphostapi.HoldObjectAction{}.ObjectType()), "takes no constraints"},
		"constrained adopt_node":  {constrainedClause(user.AdoptNodeAction{}.ObjectType()), "takes no constraints"},
		"an unknown action":       {unconstrainedClauses("test.unknown_action")[0], "unknown type"},
		"constraints missing":     {unconstrainedClauses(vfs.ReadAction{}.ObjectType())[0], "requires constraints"},
		"a scoped discovery":      {discoveryClause("echo"), "mod.services.discover_service_action: no approver can grant it"},
		"the swarm roster":        {unconstrainedClauses(user.SeeSwarmAction{}.ObjectType())[0], "mod.user.see_swarm_action: no approver can grant it"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newContractHost(t, astral.GenerateIdentity())
			asked := []*authapi.Clause{unconstrainedClauses(readObjectType)[0], tc.clause}

			got := refusalOf(t, requestContract(t, h.mod, h.app, asked))

			if !strings.HasPrefix(got, authapi.ErrInvalidClause.Error()) || !strings.Contains(got, tc.want) {
				t.Fatalf("answered %q; want an invalid clause refusal with %q", got, tc.want)
			}
			if n := len(h.user.filedRequests()); n != 0 {
				t.Fatalf("filed %d requests for a refused permit; want none", n)
			}
		})
	}
}

// TestRequestContractRefusalRows: the op refuses a query off a link, a query
// from a web origin, a caller this node does not host, this node, a call on an
// unclaimed node and a call that asks for no clause, and reads and writes no
// SwarmState entry.
func TestRequestContractRefusalRows(t *testing.T) {
	asked := unconstrainedClauses(readObjectType)
	for name, tc := range map[string]struct {
		call func(*testing.T, *contractHost) []astral.Object
		want string
	}{
		"off a link": {func(t *testing.T, h *contractHost) []astral.Object {
			q := astral.Launch(query.New(h.app, h.app, "apphost.request_contract", nil))
			q.Extra.Set("origin", astral.OriginNetwork)
			return requestContractQuery(t, h.mod, q, asked)
		}, astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error()},
		"from a web origin": {func(t *testing.T, h *contractHost) []astral.Object {
			q := astral.Launch(query.New(h.app, h.app, "apphost.request_contract", nil))
			q.Extra.Set(apphostmod.ExtraOriginWeb, "https://player.example")
			h.mod.enRoute.Set(q.Nonce, &queryEnRoute{query: q, cancel: func(error) {}})
			return requestContractQuery(t, h.mod, q, asked)
		}, astral.NewErrOriginNotAllowed("https://player.example").Error()},
		"a caller this node does not host": {func(t *testing.T, h *contractHost) []astral.Object {
			return requestContract(t, h.mod, astral.GenerateIdentity(), asked)
		}, authapi.ErrNotPermitted.Error()},
		"this node": {func(t *testing.T, h *contractHost) []astral.Object {
			return requestContract(t, h.mod, h.mod.node.Identity(), asked)
		}, authapi.ErrNotPermitted.Error()},
		"an app of another host": {func(t *testing.T, h *contractHost) []astral.Object {
			app := astral.GenerateIdentity()
			indexContract(t, h.authority, astral.GenerateIdentity(), app, hostedRoleType)
			return requestContract(t, h.mod, app, asked)
		}, authapi.ErrNotPermitted.Error()},
		"an unclaimed node": {func(t *testing.T, h *contractHost) []astral.Object {
			h.mod.User = nil
			return requestContract(t, h.mod, h.app, asked)
		}, ErrNoUser.Error()},
		"no permits": {func(t *testing.T, h *contractHost) []astral.Object {
			return requestContract(t, h.mod, h.app, nil)
		}, ErrNoClauses.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			h := newContractHost(t, astral.GenerateIdentity())

			if got := refusalOf(t, tc.call(t, h)); got != tc.want {
				t.Fatalf("answered %q; want %q", got, tc.want)
			}
			if n := h.user.called(); n != 0 {
				t.Fatalf("a refused call read or wrote SwarmState %d times; want none", n)
			}
		})
	}
}

// TestRequestContractOnUnclaimedNodeNamesNoRegistration: on a node whose
// user module holds no user, the op answers ErrNoUser, which names no
// registration, and reads and writes no SwarmState entry.
//
// why: the op answered the refusal of apphost.register on an unclaimed node,
// which names a switch this op does not read.
func TestRequestContractOnUnclaimedNodeNamesNoRegistration(t *testing.T) {
	h := newContractHost(t, astral.GenerateIdentity())
	h.user.owner = nil

	got := refusalOf(t, requestContract(t, h.mod, h.app, unconstrainedClauses(readObjectType)))

	if got != ErrNoUser.Error() {
		t.Fatalf("answered %q; want %q", got, ErrNoUser)
	}
	if n := h.user.called(); n != 0 {
		t.Fatalf("a refused call read or wrote SwarmState %d times; want none", n)
	}
}

// TestLiveChainAcceptsPrivilegedHostLink: an active link from a Privileged
// host to the app that names a request and holds the clauses asked, with no
// parent link, as the user's approval of the host's own request writes it,
// answers a second call for the same clauses at once, and nothing is filed.
// On a Member host the same link leaves the op to file a request.
func TestLiveChainAcceptsPrivilegedHostLink(t *testing.T) {
	asked := unconstrainedClauses(readObjectType, objectsapi.SearchObjectAction{}.ObjectType())
	for _, tc := range []struct {
		name    string
		powers  []string
		covered bool
	}{
		{"a manager host", []string{managerRole}, true},
		{"a Member host", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			self := astral.GenerateIdentity()
			h := newContractHost(t, self)
			h.user.powers = tc.powers
			link := indexLink(t, h.authority, self, h.app, requestIDOf(t, "request"), asked...)

			answers := requestContract(t, h.mod, h.app, asked)

			if !tc.covered {
				checkFiledAndAnswered(t, h, answers, asked)
				return
			}
			if n := len(h.user.filedRequests()); n != 0 {
				t.Fatalf("filed %d requests while the host's own link covers the permits; want none", n)
			}
			got, ok := answers[0].(*authapi.SignedContract)
			if len(answers) != 1 || !ok || !entryID(t, got).IsEqual(entryID(t, link)) {
				t.Fatalf("the op answered %v; want the host's link alone", answers)
			}
		})
	}
}

// openRequestBy returns a stored contract request that host filed for app
// with one clause for action, filed at filedAt.
func openRequestBy(host, app *astral.Identity, action string, filedAt time.Time) *userapi.SignedContractRequest {
	at := astral.Time(filedAt)
	return &userapi.SignedContractRequest{ContractRequest: &userapi.ContractRequest{
		FiledBy:  host,
		Identity: app,
		Permits:  unconstrainedClauses(action),
		FiledAt:  at,
		Timeout:  userapi.RequestDeadline(at),
	}}
}

// The outcomes of a call at an open request cap.
const (
	capRefused    = "refused"
	capReattached = "re-attached"
	capFiled      = "filed"
)

// TestRequestContractRefusesAboveOpenRequestCap: a call that would file a
// request while the app holds maxOpenContractRequestsPerApp open requests of
// this node, or this node holds maxOpenContractRequests, is refused. A
// repeated call still re-attaches, and a request that timed out or that
// another node filed does not count.
func TestRequestContractRefusesAboveOpenRequestCap(t *testing.T) {
	now := time.Now()
	for name, tc := range map[string]struct {
		seed    func(self, app *astral.Identity, i int) astral.Object
		count   int
		outcome string
	}{
		"per app": {func(self, app *astral.Identity, i int) astral.Object {
			return openRequestBy(self, app, fmt.Sprintf("test.action_%d", i), now)
		}, maxOpenContractRequestsPerApp, capRefused},
		"per node": {func(self, _ *astral.Identity, _ int) astral.Object {
			return openRequestBy(self, astral.GenerateIdentity(), readObjectType, now)
		}, maxOpenContractRequests, capRefused},
		"a repeated call at the cap": {func(self, app *astral.Identity, i int) astral.Object {
			return openRequestBy(self, app, []string{readObjectType, "test.a", "test.b", "test.c"}[i], now)
		}, maxOpenContractRequestsPerApp, capReattached},
		"timed out": {func(self, app *astral.Identity, i int) astral.Object {
			return openRequestBy(self, app, fmt.Sprintf("test.action_%d", i), now.Add(-2*time.Hour))
		}, maxOpenContractRequests, capFiled},
		"filed by another node": {func(_, app *astral.Identity, i int) astral.Object {
			return openRequestBy(astral.GenerateIdentity(), app, fmt.Sprintf("test.action_%d", i), now)
		}, maxOpenContractRequests, capFiled},
	} {
		t.Run(name, func(t *testing.T) {
			h := newContractHost(t, astral.GenerateIdentity())
			for i := range tc.count {
				h.user.seeded = append(h.user.seeded, tc.seed(h.mod.node.Identity(), h.app, i))
			}

			answers := requestContract(t, h.mod, h.app, unconstrainedClauses(readObjectType))

			checkCapOutcome(t, h, answers, tc.outcome)
		})
	}
}

// checkCapOutcome fails unless the call that answered answers had the
// outcome want.
func checkCapOutcome(t *testing.T, h *contractHost, answers []astral.Object, want string) {
	t.Helper()
	filed := len(h.user.filedRequests())
	switch want {
	case capFiled:
		checkFiledAndAnswered(t, h, answers, unconstrainedClauses(readObjectType))
	case capReattached:
		if filed != 0 || len(answers) != 3 {
			t.Fatalf("a repeated call at the cap filed %d requests and answered %v; want it to re-attach", filed, answers)
		}
	case capRefused:
		if got := refusalOf(t, answers); got != ErrTooManyOpenRequests.Error() {
			t.Fatalf("answered %q; want %q", got, ErrTooManyOpenRequests)
		}
		if filed != 0 {
			t.Fatalf("filed %d requests above the cap; want none", filed)
		}
	}
}

// signedLink returns the contract an issuer and a subject sign with their
// keys, assembled from a proposal and one ContractSignature of each party as
// the Assembler reactor does.
func signedLink(t *testing.T, issuer, subject *crypto.PrivateKey, requestID *astral.ObjectID, clauses ...*authapi.Clause) *authapi.SignedContract {
	t.Helper()
	c := &authapi.Contract{
		Issuer:    secp256k1api.Identity(secp256k1api.PublicKey(issuer)),
		Subject:   secp256k1api.Identity(secp256k1api.PublicKey(subject)),
		Clauses:   clauses,
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
		RequestID: requestID,
	}
	p := &userapi.SignedContractProposal{ContractProposal: &userapi.ContractProposal{Contract: c, ProposedBy: c.Issuer}}
	proposalID := entryID(t, p)
	var sigs []*userapi.ContractSignature
	for _, key := range []*crypto.PrivateKey{issuer, subject} {
		sig, err := secp256k1mod.SignASN1(key, c.SignableHash())
		if err != nil {
			t.Fatalf("sign: %v", err)
		}
		sigs = append(sigs, &userapi.ContractSignature{ProposalID: proposalID, Signer: secp256k1api.Identity(secp256k1api.PublicKey(key)), Sig: sig})
	}
	sc := userapi.AssembleContract(p, sigs)
	if sc == nil {
		t.Fatal("the proposal did not assemble")
	}
	return sc
}

// TestContractReadViaFindHasTheStoredObjectID: a chain link with a
// RequestID, constrained clauses and both signatures, assembled as the
// Assembler reactor does and stored in the auth index, is answered by the op
// with the object ID of the stored contract, so both signatures still verify.
func TestContractReadViaFindHasTheStoredObjectID(t *testing.T) {
	approverKey, hostKey, appKey := secp256k1api.New(), secp256k1api.New(), secp256k1api.New()
	self := secp256k1api.Identity(secp256k1api.PublicKey(hostKey))
	h := newContractHost(t, self)
	h.app = secp256k1api.Identity(secp256k1api.PublicKey(appKey))
	indexContract(t, h.authority, self, h.app, hostedRoleType)
	h.user.members = []*astral.Identity{secp256k1api.Identity(secp256k1api.PublicKey(approverKey))}

	request := requestIDOf(t, "request")
	asked := []*authapi.Clause{vfsReadClause(astral.GenerateIdentity()), unconstrainedClauses(readObjectType)[0]}
	parent := signedLink(t, approverKey, hostKey, request, delegable(asked[0], 1), delegable(asked[1], 1))
	link := signedLink(t, hostKey, appKey, request, asked...)
	for _, sc := range []*authapi.SignedContract{parent, link} {
		if err := h.authority.IndexContract(astral.NewContext(nil), sc); err != nil {
			t.Fatalf("index: %v", err)
		}
	}

	answers := requestContract(t, h.mod, h.app, asked)

	got, ok := answers[0].(*authapi.SignedContract)
	if len(answers) != 1 || !ok {
		t.Fatalf("the op answered %v; want the stored link alone", answers)
	}
	if !entryID(t, got).IsEqual(entryID(t, link)) || !entryID(t, got.Contract).IsEqual(entryID(t, link.Contract)) {
		t.Fatalf("the op answered the contract %v; want the stored %v", entryID(t, got), entryID(t, link))
	}
	for key, sig := range map[*crypto.PrivateKey]*crypto.Signature{hostKey: got.IssuerSig, appKey: got.SubjectSig} {
		if err := secp256k1mod.VerifyASN1(secp256k1api.PublicKey(key), got.SignableHash(), sig); err != nil {
			t.Fatalf("a signature of the answered link does not verify: %v", err)
		}
	}
}

// TestUndelegableZeroesTheHopCount: a requested clause enters the app's link
// with Delegation zero, and the clause the app sent is left as it was.
func TestUndelegableZeroesTheHopCount(t *testing.T) {
	asked := &authapi.Clause{Type: "mod.user.see_swarm_action", Delegation: 2}
	got := undelegable([]*authapi.Clause{asked, nil})
	if len(got) != 1 || got[0].Delegation != 0 || got[0].Type != asked.Type {
		t.Fatalf("undelegable answered %+v; want one permit with Delegation 0", got)
	}
	if asked.Delegation != 2 {
		t.Fatal("undelegable changed the app's permit")
	}
}
