package apphost

import (
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// resultHost is node self hosting app requests: its auth runs the two clauses
// of ApproveCustomRequestAction over u, and it signs with any key.
type resultHost struct {
	mod  *Module
	u    *appRequestUser
	self *astral.Identity
}

// newResultHost returns the host self whose SwarmState holds entries, and on
// which holder holds ManageSwarmAction.
func newResultHost(t *testing.T, self, holder *astral.Identity, entries ...astral.Object) *resultHost {
	t.Helper()
	u := newAppRequestUser(t, self, entries...)
	u.powers[holder.String()] = []string{manageSwarmAction}
	authority := &clauseAuth{}
	mod := &Module{Deps: Deps{Auth: authority, Crypto: serveAppsKeys{}}, node: &serveAppsNode{id: self}, OptionalDeps: OptionalDeps{User: u}}
	authority.clauses = []authmod.TypedHandler{mod.approveCustomRequestAuthorizer(), mod.holderApproveCustomRequestAuthorizer()}
	return &resultHost{mod: mod, u: u, self: self}
}

// react runs the reactor of h once over its SwarmState with expelled expelled
// and returns what it writes.
func (h *resultHost) react(t *testing.T, expelled ...*astral.Identity) []astral.Object {
	t.Helper()
	var entries []astral.Object
	for _, id := range h.u.ids {
		entries = append(entries, h.u.entries[*id])
	}
	v := &answerView{entries: entries, expelled: expelled}
	out, err := usermod.ReactOn(h.mod.closeCustomRequest).React(astral.NewContext(nil), v)
	if err != nil {
		t.Fatalf("react: %v", err)
	}
	return out
}

// requireResult fails unless out is one result of h that closes req with
// answer as verdict.
func (h *resultHost) requireResult(t *testing.T, out []astral.Object, req, answer astral.Object, verdict apphostapi.CustomVerdict) {
	t.Helper()
	if len(out) != 1 {
		t.Fatalf("wrote %v; want one result", out)
	}
	r, ok := out[0].(*apphostapi.SignedCustomRequestResult)
	if !ok || r.IsNil() || r.HostSig == nil {
		t.Fatalf("wrote %v; want a signed result", out[0])
	}
	if !r.Host.IsEqual(h.self) || !r.RequestID.IsEqual(entryID(t, req)) || !r.AnswerID.IsEqual(entryID(t, answer)) || r.Verdict != verdict {
		t.Fatalf("result %+v; want host %v closing %v with %v as %v", r.CustomRequestResult, h.self, entryID(t, req), entryID(t, answer), verdict)
	}
}

// requireNothing fails unless out is empty.
func requireNothing(t *testing.T, out []astral.Object, why string) {
	t.Helper()
	if len(out) != 0 {
		t.Fatalf("%s: wrote %v; want nothing", why, out)
	}
}

// TestResultForUserApproval: the user's approval of an app request of level
// user that this node filed gets this node's result, approved, naming the
// request and the approval. A holder's approval of a request of level
// manage_swarm gets one too.
func TestResultForUserApproval(t *testing.T) {
	self, holder := astral.GenerateIdentity(), astral.GenerateIdentity()

	req := customRequestFiledBy(self, astral.GenerateIdentity(), apphostapi.ApproverUser)
	h := newResultHost(t, self, holder, req)
	approval := idApproval(h.u.owner, entryID(t, req))
	h.u.add(t, approval)
	h.requireResult(t, h.react(t), req, approval, apphostapi.CustomApproved)

	req = customRequestFiledBy(self, astral.GenerateIdentity(), apphostapi.ApproverManageSwarm)
	approval = idApproval(holder, entryID(t, req))
	h = newResultHost(t, self, holder, req, approval)
	h.requireResult(t, h.react(t), req, approval, apphostapi.CustomApproved)
}

// TestDeclineEndsAppRequest: the user's decline of an app request of level
// user, and a holder's decline of one of level manage_swarm, get this node's
// result, declined, as an approval would.
func TestDeclineEndsAppRequest(t *testing.T) {
	self, holder := astral.GenerateIdentity(), astral.GenerateIdentity()

	req := customRequestFiledBy(self, astral.GenerateIdentity(), apphostapi.ApproverUser)
	h := newResultHost(t, self, holder, req)
	decline := idDecline(h.u.owner, entryID(t, req))
	h.u.add(t, decline)
	h.requireResult(t, h.react(t), req, decline, apphostapi.CustomDeclined)

	req = customRequestFiledBy(self, astral.GenerateIdentity(), apphostapi.ApproverManageSwarm)
	decline = idDecline(holder, entryID(t, req))
	h = newResultHost(t, self, holder, req, decline)
	h.requireResult(t, h.react(t), req, decline, apphostapi.CustomDeclined)
}

// TestResultIgnoresApprovalOfNonHolder: at level manage_swarm, the approval
// and the decline of a node without ManageSwarmAction, this node's own
// included, and an answer of an expelled holder are traces: alone they get no
// result, and the first answer after them that a holder gives is the one the
// result names.
func TestResultIgnoresApprovalOfNonHolder(t *testing.T) {
	self, holder, member, expelled := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	req := customRequestFiledBy(self, astral.GenerateIdentity(), apphostapi.ApproverManageSwarm)
	id := entryID(t, req)
	h := newResultHost(t, self, holder, req, idApproval(member, id), idDecline(member, id), idApproval(self, id), idApproval(expelled, id))
	h.u.powers[expelled.String()] = []string{manageSwarmAction}
	requireNothing(t, h.react(t, expelled), "answers of non-holders and of an expelled holder")

	approval := idApproval(holder, id)
	h.u.add(t, approval)
	h.requireResult(t, h.react(t, expelled), req, approval, apphostapi.CustomApproved)
}

// TestResultIgnoresNodeDeclineOfUserLevel: at level user, a node's decline or
// approval, a holder's included, is a trace the host ignores, and the user's
// approval after it is the answer the result names.
func TestResultIgnoresNodeDeclineOfUserLevel(t *testing.T) {
	self, holder := astral.GenerateIdentity(), astral.GenerateIdentity()
	req := customRequestFiledBy(self, astral.GenerateIdentity(), apphostapi.ApproverUser)
	id := entryID(t, req)
	h := newResultHost(t, self, holder, req, idDecline(holder, id), idDecline(self, id), idApproval(holder, id))
	requireNothing(t, h.react(t), "node answers of a user-level request")

	approval := idApproval(h.u.owner, id)
	h.u.add(t, approval)
	h.requireResult(t, h.react(t), req, approval, apphostapi.CustomApproved)
}

// TestLateApprovalReadsExpired: an approval of a request whose Timeout has
// passed gets no result, so the app hears expired.
func TestLateApprovalReadsExpired(t *testing.T) {
	self, holder := astral.GenerateIdentity(), astral.GenerateIdentity()
	req := customRequestFiledBy(self, astral.GenerateIdentity(), apphostapi.ApproverUser)
	req.FiledAt = astral.Time(time.Now().Add(-2 * user.RequestTimeout))
	req.Timeout = user.RequestDeadline(req.FiledAt)
	h := newResultHost(t, self, holder, req)
	h.u.add(t, idApproval(h.u.owner, entryID(t, req)))
	requireNothing(t, h.react(t), "an approval after the Timeout")
}

// TestResultWrittenOnce: once the set holds this node's result of the
// request, a later pass writes nothing, whatever answers follow. A result
// another node signed does not stop this node.
func TestResultWrittenOnce(t *testing.T) {
	self, holder, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	req := customRequestFiledBy(self, astral.GenerateIdentity(), apphostapi.ApproverManageSwarm)
	id := entryID(t, req)
	approval := idApproval(holder, id)
	h := newResultHost(t, self, holder, req, approval)

	first := h.react(t)
	h.requireResult(t, first, req, approval, apphostapi.CustomApproved)
	h.u.add(t, resultOf(other, id, entryID(t, approval), apphostapi.CustomApproved))
	h.requireResult(t, h.react(t), req, approval, apphostapi.CustomApproved)

	h.u.add(t, first[0], idDecline(h.u.owner, id))
	requireNothing(t, h.react(t), "a pass after this node's result")
}

// TestOnlyTheFilerWritesTheResult: a request another node filed, and a
// request of this node while this node is expelled, get no result from this
// node, approved or not.
func TestOnlyTheFilerWritesTheResult(t *testing.T) {
	self, holder, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()

	foreign := customRequestFiledBy(other, astral.GenerateIdentity(), apphostapi.ApproverUser)
	h := newResultHost(t, self, holder, foreign)
	h.u.add(t, idApproval(h.u.owner, entryID(t, foreign)))
	requireNothing(t, h.react(t), "a request another node filed")

	own := customRequestFiledBy(self, astral.GenerateIdentity(), apphostapi.ApproverUser)
	h = newResultHost(t, self, holder, own)
	h.u.add(t, idApproval(h.u.owner, entryID(t, own)))
	requireNothing(t, h.react(t, self), "a request of an expelled host")
}
