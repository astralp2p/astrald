package apphost

import (
	"slices"
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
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
// ErrRequestFromFuture, approves with this node's Approval when the host
// clause of host or the ManageSwarm holder allows the actor, and
// answers ErrNoPower otherwise. It records the requests it is asked about.
type answeringUser struct {
	*requestsUser
	host   *Module
	holder *astral.Identity
	asked  []*astral.ObjectID
}

func (u *answeringUser) AnswerAs(ctx *astral.Context, actor *astral.Identity, id *astral.ObjectID, _ bool, _ usermod.AnswerSigner) ([]astral.Object, error) {
	u.asked = append(u.asked, id)
	if r, ok := u.entries[*id].(*apphostapi.SignedRegisterIdentityRequest); ok && time.Now().Before(r.FiledAt.Time()) {
		return nil, usermod.ErrRequestFromFuture
	}
	action := &apphostapi.ApproveAppRegistrationAction{Action: auth.NewAction(actor), RequestID: id}
	if !actor.IsEqual(u.holder) && !u.host.AuthorizeApproveAppRegistration(ctx, action) {
		return nil, usermod.ErrNoPower
	}
	return []astral.Object{&user.SignedApproval{Approval: user.NewApproval(u.host.node.Identity(), id)}}, nil
}

// autoAnswerHost returns the module of node self with register_self_approve
// set to on, whose SwarmState is v, and whose user module approves for the
// ManageSwarm holder too.
func autoAnswerHost(t *testing.T, self *astral.Identity, on bool, holder *astral.Identity, v *answerView) (*Module, *answeringUser) {
	t.Helper()
	mod := hostModule(t, self, on, v.entries...)
	u := &answeringUser{requestsUser: mod.User.(*requestsUser), host: mod, holder: holder}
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
		a, ok := obj.(*user.SignedApproval)
		if !ok || a.IsNil() || !a.Issuer.IsEqual(issuer) {
			t.Fatalf("wrote %v; want only Approvals by %v", obj, issuer)
		}
		got = append(got, a.RequestID)
	}
	if !slices.EqualFunc(got, want, (*astral.ObjectID).IsEqual) {
		t.Fatalf("approved %v; want %v", got, want)
	}
}

// TestAutoAnswerManageSwarmNodeApprovesForeignRegistration: a ManageSwarm node
// with the switch off approves the open registration another host filed, and
// leaves an expired one without asking.
func TestAutoAnswerManageSwarmNodeApprovesForeignRegistration(t *testing.T) {
	self, host := astral.GenerateIdentity(), astral.GenerateIdentity()
	open, expired := registrationFiledBy(host), registrationFiledBy(host)
	expired.FiledAt = astral.Time(time.Now().Add(-2 * user.RequestTimeout))
	expired.Timeout = user.RequestDeadline(expired.FiledAt)
	v := &answerView{entries: []astral.Object{expired, open}}
	mod, u := autoAnswerHost(t, self, false, self, v)

	requireApprovals(t, autoAnswers(t, mod, v), self, entryID(t, open))
	if !slices.EqualFunc(u.asked, []*astral.ObjectID{entryID(t, open)}, (*astral.ObjectID).IsEqual) {
		t.Fatalf("asked AnswerAs about %v; want only the open request", u.asked)
	}
}

// TestAutoAnswerHostApprovesOwnRegistrationWhenSwitchOn: a host that holds
// no ManageSwarmAction approves, with the switch on, the registration it filed, and not
// the registration of another host.
func TestAutoAnswerHostApprovesOwnRegistrationWhenSwitchOn(t *testing.T) {
	self, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	foreign, own := registrationFiledBy(other), registrationFiledBy(self)
	v := &answerView{entries: []astral.Object{foreign, own}}
	mod, _ := autoAnswerHost(t, self, true, nil, v)

	requireApprovals(t, autoAnswers(t, mod, v), self, entryID(t, own))
}

// TestAutoAnswerMemberWithSwitchOffWritesNothing: a host that holds
// no ManageSwarmAction, with the switch off, approves no registration, its own
// included, and reports no error: no power is not a fault.
func TestAutoAnswerMemberWithSwitchOffWritesNothing(t *testing.T) {
	self, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	foreign, own := registrationFiledBy(other), registrationFiledBy(self)
	v := &answerView{entries: []astral.Object{foreign, own}}
	mod, u := autoAnswerHost(t, self, false, nil, v)

	requireApprovals(t, autoAnswers(t, mod, v), self)
	if len(u.asked) != 2 {
		t.Fatalf("asked AnswerAs about %v; want both requests, since auth decides", u.asked)
	}
}

// TestAutoAnswerSkipsRequestOfExpelledFiler: a ManageSwarm node answers no
// registration whose filer is expelled, and asks nothing about it.
func TestAutoAnswerSkipsRequestOfExpelledFiler(t *testing.T) {
	self, expelled := astral.GenerateIdentity(), astral.GenerateIdentity()
	v := &answerView{entries: []astral.Object{registrationFiledBy(expelled)}, expelled: []*astral.Identity{expelled}}
	mod, u := autoAnswerHost(t, self, true, self, v)

	requireApprovals(t, autoAnswers(t, mod, v), self)
	if len(u.asked) != 0 {
		t.Fatalf("asked AnswerAs about %v; want nothing", u.asked)
	}
}

// TestAutoAnswerIgnoresRequestAlreadyAnsweredByThisNode: a ManageSwarm node
// writes nothing for a registration it approved or declined, and still
// approves one that only another node answered.
func TestAutoAnswerIgnoresRequestAlreadyAnsweredByThisNode(t *testing.T) {
	self, other, host := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	approved, declined, foreign := registrationFiledBy(host), registrationFiledBy(host), registrationFiledBy(host)
	declined.Name, foreign.Name = "declined", "foreign"
	v := &answerView{entries: []astral.Object{
		approved, declined, foreign,
		&user.SignedApproval{Approval: user.NewApproval(self, entryID(t, approved))},
		&user.SignedDecline{Decline: user.NewDecline(self, entryID(t, declined))},
		&user.SignedApproval{Approval: user.NewApproval(other, entryID(t, foreign))},
	}}
	mod, u := autoAnswerHost(t, self, true, self, v)

	requireApprovals(t, autoAnswers(t, mod, v), self, entryID(t, foreign))
	if len(u.asked) != 1 {
		t.Fatalf("asked AnswerAs about %v; want only the request another node answered", u.asked)
	}
}

// TestAutoAnswerWaitsForFiledAt: a ManageSwarm node writes nothing and
// reports no error for a registration filed 200 ms ahead, and a pass after
// its FiledAt approves it.
//
// why: a host whose clock runs ahead files such a request, and AnswerAs
// refuses it until its FiledAt.
func TestAutoAnswerWaitsForFiledAt(t *testing.T) {
	self, host := astral.GenerateIdentity(), astral.GenerateIdentity()
	req := registrationFiledBy(host)
	filedAt := time.Now().Add(200 * time.Millisecond)
	req.FiledAt, req.Timeout = astral.Time(filedAt), user.RequestDeadline(astral.Time(filedAt))
	v := &answerView{entries: []astral.Object{req}}
	mod, _ := autoAnswerHost(t, self, false, self, v)

	requireApprovals(t, autoAnswers(t, mod, v), self)
	time.Sleep(time.Until(filedAt))
	requireApprovals(t, autoAnswers(t, mod, v), self, entryID(t, req))
}

// TestAutoAnswerHonoursUserDecline: a ManageSwarm node writes nothing for a
// registration the user declined, asks nothing about it, and still approves
// one only another member declined (c7_decline).
func TestAutoAnswerHonoursUserDecline(t *testing.T) {
	self, other, host := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	declined, foreign := registrationFiledBy(host), registrationFiledBy(host)
	foreign.Name = "foreign"
	v := &answerView{entries: []astral.Object{declined, foreign}}
	mod, u := autoAnswerHost(t, self, true, self, v)
	v.entries = append(v.entries,
		&user.SignedDecline{Decline: user.NewDecline(mod.User.Identity(), entryID(t, declined))},
		&user.SignedDecline{Decline: user.NewDecline(other, entryID(t, foreign))},
	)

	requireApprovals(t, autoAnswers(t, mod, v), self, entryID(t, foreign))
	if !slices.EqualFunc(u.asked, []*astral.ObjectID{entryID(t, foreign)}, (*astral.ObjectID).IsEqual) {
		t.Fatalf("asked AnswerAs about %v; want only the request the user did not decline", u.asked)
	}
}
