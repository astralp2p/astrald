package apphost

import (
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// answerView is a SwarmView over fixed entries that expels the identities in
// expelled.
type answerView struct {
	entries  []astral.Object
	expelled []*astral.Identity
}

func (v *answerView) Each(fn func(id *astral.ObjectID, obj astral.Object) bool) {
	for _, obj := range v.entries {
		id, _ := astral.ResolveObjectID(obj)
		if !fn(id, obj) {
			return
		}
	}
}

func (v *answerView) Get(id *astral.ObjectID) (found astral.Object, ok bool) {
	v.Each(func(eid *astral.ObjectID, obj astral.Object) bool {
		if eid.IsEqual(id) {
			found = obj
		}
		return found == nil
	})
	return found, found != nil
}

func (v *answerView) Expelled(id *astral.Identity) bool {
	return slices.ContainsFunc(v.expelled, id.IsEqual)
}

// answeringUser answers as AnswerAs in mod/user does for an app
// registration: it refuses a request filed later than now with
// ErrRequestFromFuture, approves with this node's Approval when selfApproves
// of host or the Privileged identity privileged allows the actor, and
// answers ErrNoPower otherwise. It records the requests it is asked about.
type answeringUser struct {
	*requestsUser
	host       *Module
	privileged *astral.Identity
	asked      []*astral.ObjectID
}

func (u *answeringUser) AnswerAs(ctx *astral.Context, actor *astral.Identity, id *astral.ObjectID, _ bool) ([]astral.Object, error) {
	u.asked = append(u.asked, id)
	if r, ok := u.entries[*id].(*apphost.SignedRegisterIdentityRequest); ok && time.Now().Before(r.FiledAt.Time()) {
		return nil, usermod.ErrRequestFromFuture
	}
	action := &apphost.ApproveAppRegistrationAction{Check: auth.NewCheck(actor), RequestID: id}
	if !actor.IsEqual(u.privileged) && !u.host.selfApproves(ctx, action) {
		return nil, usermod.ErrNoPower
	}
	return []astral.Object{&userapi.SignedApproval{Approval: userapi.NewApproval(u.host.node.Identity(), id)}}, nil
}

// autoAnswerHost returns the module of node self with register_self_approve
// set to on, whose SwarmState is v, and whose user module approves for the
// Privileged identity privileged too.
func autoAnswerHost(t *testing.T, self *astral.Identity, on bool, privileged *astral.Identity, v *answerView) (*Module, *answeringUser) {
	t.Helper()
	mod := hostModule(t, self, on, v.entries...)
	u := &answeringUser{requestsUser: mod.User.(*requestsUser), host: mod, privileged: privileged}
	mod.User = u
	return mod, u
}

// autoAnswers runs the reactor of mod over v once and returns what it writes.
func autoAnswers(t *testing.T, mod *Module, v *answerView) []astral.Object {
	t.Helper()
	out, err := usermod.ReactOn(mod.autoAnswer).React(astral.NewContext(nil), v)
	if err != nil {
		t.Fatalf("react: %v", err)
	}
	return out
}

// requireApprovals fails unless out holds exactly an Approval by issuer of
// each request in want, in order.
func requireApprovals(t *testing.T, out []astral.Object, issuer *astral.Identity, want ...*astral.ObjectID) {
	t.Helper()
	var got []*astral.ObjectID
	for _, obj := range out {
		a, ok := obj.(*userapi.SignedApproval)
		if !ok || a.IsNil() || !a.Issuer.IsEqual(issuer) {
			t.Fatalf("wrote %v; want only Approvals by %v", obj, issuer)
		}
		got = append(got, a.RequestID)
	}
	if !slices.EqualFunc(got, want, (*astral.ObjectID).IsEqual) {
		t.Fatalf("approved %v; want %v", got, want)
	}
}

// TestAutoAnswerPrivilegedNodeLeavesForeignRegistration: a Privileged node
// approves no registration another host filed, with the switch on or off, and
// asks nothing about it, though auth would let it approve.
//
// why: only the host approves with no user.answer_request, and only its own
// apps; a manager approves another host's app through the op alone.
func TestAutoAnswerPrivilegedNodeLeavesForeignRegistration(t *testing.T) {
	for _, on := range []bool{false, true} {
		self, host := astral.GenerateIdentity(), astral.GenerateIdentity()
		v := &answerView{entries: []astral.Object{registrationFiledBy(host)}}
		mod, u := autoAnswerHost(t, self, on, self, v)

		requireApprovals(t, autoAnswers(t, mod, v), self)
		if len(u.asked) != 0 {
			t.Fatalf("switch %v: asked AnswerAs about %v; want nothing", on, u.asked)
		}
	}
}

// TestAutoAnswerHostApprovesOwnRegistrationWhenSwitchOn: a host that is not
// Privileged approves, with the switch on, the open registration it filed,
// and not the registration of another host. It leaves an expired one of its
// own without asking.
func TestAutoAnswerHostApprovesOwnRegistrationWhenSwitchOn(t *testing.T) {
	self, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	foreign, own, expired := registrationFiledBy(other), registrationFiledBy(self), registrationFiledBy(self)
	expired.FiledAt = astral.Time(time.Now().Add(-2 * userapi.RequestTimeout))
	expired.Timeout = userapi.RequestDeadline(expired.FiledAt)
	v := &answerView{entries: []astral.Object{foreign, expired, own}}
	mod, u := autoAnswerHost(t, self, true, nil, v)

	requireApprovals(t, autoAnswers(t, mod, v), self, entryID(t, own))
	if !slices.EqualFunc(u.asked, []*astral.ObjectID{entryID(t, own)}, (*astral.ObjectID).IsEqual) {
		t.Fatalf("asked AnswerAs about %v; want only the open request of this node", u.asked)
	}
}

// TestAutoAnswerSwitchOffWritesNothing: with the switch off, a host approves
// no registration, its own included, whether it is Privileged or not, and
// asks nothing: its registrations wait for user.answer_request.
//
// why the Privileged host too: the manager role lets it approve its own
// registration through the op, and the reactor must not use that power.
func TestAutoAnswerSwitchOffWritesNothing(t *testing.T) {
	for _, privileged := range []bool{false, true} {
		self, other := astral.GenerateIdentity(), astral.GenerateIdentity()
		foreign, own := registrationFiledBy(other), registrationFiledBy(self)
		v := &answerView{entries: []astral.Object{foreign, own}}
		var power *astral.Identity
		if privileged {
			power = self
		}
		mod, u := autoAnswerHost(t, self, false, power, v)

		requireApprovals(t, autoAnswers(t, mod, v), self)
		if len(u.asked) != 0 {
			t.Fatalf("privileged %v: asked AnswerAs about %v; want nothing", privileged, u.asked)
		}
	}
}

// TestAutoAnswerSkipsRequestOfExpelledFiler: a host with the switch on that
// the set expels answers no registration of its own, and asks nothing about
// it.
func TestAutoAnswerSkipsRequestOfExpelledFiler(t *testing.T) {
	self := astral.GenerateIdentity()
	v := &answerView{entries: []astral.Object{registrationFiledBy(self)}, expelled: []*astral.Identity{self}}
	mod, u := autoAnswerHost(t, self, true, nil, v)

	requireApprovals(t, autoAnswers(t, mod, v), self)
	if len(u.asked) != 0 {
		t.Fatalf("asked AnswerAs about %v; want nothing", u.asked)
	}
}

// TestAutoAnswerIgnoresRequestAlreadyAnswered: a host with the switch on
// writes nothing for a registration of its own that it approved or declined,
// or the swarm user declined, and still approves one that only another node
// answered. An answer that names no request, a member may sign one, answers
// nothing and breaks no lookup.
func TestAutoAnswerIgnoresRequestAlreadyAnswered(t *testing.T) {
	self, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	approved, declined, vetoed, foreign := registrationFiledBy(self), registrationFiledBy(self), registrationFiledBy(self), registrationFiledBy(self)
	declined.Name, vetoed.Name, foreign.Name = "declined", "vetoed", "foreign"
	v := &answerView{entries: []astral.Object{
		approved, declined, vetoed, foreign,
		&userapi.SignedApproval{Approval: userapi.NewApproval(self, nil)},
		&userapi.SignedDecline{Decline: userapi.NewDecline(self, nil)},
		&userapi.SignedApproval{Approval: userapi.NewApproval(self, entryID(t, approved))},
		&userapi.SignedDecline{Decline: userapi.NewDecline(self, entryID(t, declined))},
		&userapi.SignedApproval{Approval: userapi.NewApproval(other, entryID(t, foreign))},
	}}
	mod, u := autoAnswerHost(t, self, true, nil, v)
	swarmUser := mod.User.Identity()
	v.entries = append(v.entries,
		&userapi.SignedDecline{Decline: userapi.NewDecline(swarmUser, nil)},
		&userapi.SignedDecline{Decline: userapi.NewDecline(swarmUser, entryID(t, vetoed))})

	requireApprovals(t, autoAnswers(t, mod, v), self, entryID(t, foreign))
	if len(u.asked) != 1 {
		t.Fatalf("asked AnswerAs about %v; want only the request another node answered", u.asked)
	}
}

// TestAutoAnswerWaitsForFiledAt: a host with the switch on writes nothing and
// reports no error for a registration of its own filed 200 ms ahead, and a
// pass after its FiledAt approves it.
//
// why: a host whose clock runs ahead files such a request, and AnswerAs
// refuses it until its FiledAt.
func TestAutoAnswerWaitsForFiledAt(t *testing.T) {
	self := astral.GenerateIdentity()
	req := registrationFiledBy(self)
	filedAt := time.Now().Add(200 * time.Millisecond)
	req.FiledAt, req.Timeout = astral.Time(filedAt), userapi.RequestDeadline(astral.Time(filedAt))
	v := &answerView{entries: []astral.Object{req}}
	mod, _ := autoAnswerHost(t, self, true, nil, v)

	requireApprovals(t, autoAnswers(t, mod, v), self)
	time.Sleep(time.Until(filedAt))
	requireApprovals(t, autoAnswers(t, mod, v), self, entryID(t, req))
}
