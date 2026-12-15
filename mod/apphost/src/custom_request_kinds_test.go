package apphost

import (
	"strings"
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// customRequestFiledBy returns a stored app request that host filed for app
// at level, open for user.RequestTimeout.
func customRequestFiledBy(host, app *astral.Identity, level apphostapi.ApproverLevel) *apphostapi.SignedCustomRequest {
	return &apphostapi.SignedCustomRequest{
		CustomRequest: apphostapi.NewCustomRequest(host, app, level, "Pay 5 EUR?", []byte("payload"), 0),
	}
}

// idApproval returns issuer's stored Approval of the request id.
func idApproval(issuer *astral.Identity, id *astral.ObjectID) *user.SignedApproval {
	return &user.SignedApproval{Approval: user.NewApproval(issuer, id)}
}

// idDecline returns issuer's stored Decline of the request id.
func idDecline(issuer *astral.Identity, id *astral.ObjectID) *user.SignedDecline {
	return &user.SignedDecline{Decline: user.NewDecline(issuer, id)}
}

// resultOf returns host's stored result that closes the request req with the
// answer answer as verdict.
func resultOf(host *astral.Identity, req, answer *astral.ObjectID, verdict apphostapi.CustomVerdict) *apphostapi.SignedCustomRequestResult {
	return &apphostapi.SignedCustomRequestResult{CustomRequestResult: &apphostapi.CustomRequestResult{
		Host: host, RequestID: req, AnswerID: answer, Verdict: verdict,
	}}
}

// entrySet is a usermod.SwarmSet over fixed entries, in the order added.
type entrySet struct {
	ids     []*astral.ObjectID
	entries map[astral.ObjectID]astral.Object
}

func newEntrySet(t *testing.T, entries ...astral.Object) *entrySet {
	t.Helper()
	s := &entrySet{entries: map[astral.ObjectID]astral.Object{}}
	for _, e := range entries {
		id := entryID(t, e)
		s.ids = append(s.ids, id)
		s.entries[*id] = e
	}
	return s
}

func (s *entrySet) Each(fn func(id *astral.ObjectID, obj astral.Object) bool) {
	for _, id := range s.ids {
		if !fn(id, s.entries[*id]) {
			return
		}
	}
}

func (s *entrySet) Get(id *astral.ObjectID) (astral.Object, bool) {
	if id == nil {
		return nil, false
	}
	obj, ok := s.entries[*id]
	return obj, ok
}

// TestCustomRequestKindValid: the app request kind reads the host's
// signature on the body and the window of the body, ends with a result entry,
// and admits only a body ValidBody accepts: each bound of the display text,
// the payload and the timeout, at and past the limit, a level outside the
// two, and a zero app.
func TestCustomRequestKindValid(t *testing.T) {
	k := customRequestKind
	host, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	req := customRequestFiledBy(host, app, apphostapi.ApproverUser)
	req.FiledBySig = &crypto.Signature{Scheme: crypto.SchemeASN1, Data: astral.Bytes16("sig")}

	if k.Type != (apphostapi.SignedCustomRequest{}).ObjectType() || k.Result != usermod.ResultEntry {
		t.Fatalf("kind %v ended by %v; want the app request ended by a result entry", k.Type, k.Result)
	}
	if s := k.Signing(req); !s.Signer.IsEqual(host) || s.Sig != req.FiledBySig || s.Body != req.CustomRequest {
		t.Fatalf("signing %+v; want the host's signature on the body", s)
	}
	if s := k.Signing(&apphostapi.SignedCustomRequest{}); s != (usermod.SwarmSigning{}) {
		t.Errorf("signing of a request without body %+v; want none", s)
	}
	body := req.CustomRequest
	if filedAt, timeout := k.Window(body); !filedAt.Equal(body.FiledAt.Time()) || !timeout.Equal(body.Timeout.Time()) {
		t.Errorf("window %v-%v; want %v-%v", filedAt, timeout, body.FiledAt.Time(), body.Timeout.Time())
	}

	for _, c := range []struct {
		name  string
		edit  func(r *apphostapi.CustomRequest)
		valid bool
	}{
		{"as filed", func(*apphostapi.CustomRequest) {}, true},
		{"manage_swarm level", func(r *apphostapi.CustomRequest) { r.Approver = apphostapi.ApproverManageSwarm }, true},
		{"display text at the limit", func(r *apphostapi.CustomRequest) {
			r.DisplayText = astral.String8(strings.Repeat("a", apphostapi.MaxCustomDisplayText))
		}, true},
		{"display text past the limit", func(r *apphostapi.CustomRequest) {
			r.DisplayText = astral.String8(strings.Repeat("a", apphostapi.MaxCustomDisplayText+1))
		}, false},
		{"display text not printable", func(r *apphostapi.CustomRequest) { r.DisplayText = "pay\nnow" }, false},
		{"no display text", func(r *apphostapi.CustomRequest) { r.DisplayText = "" }, true},
		{"payload at the limit", func(r *apphostapi.CustomRequest) {
			r.Payload = make(astral.Bytes16, apphostapi.MaxCustomPayload)
		}, true},
		{"payload past the limit", func(r *apphostapi.CustomRequest) {
			r.Payload = make(astral.Bytes16, apphostapi.MaxCustomPayload+1)
		}, false},
		{"open for user.RequestTimeout", func(r *apphostapi.CustomRequest) { r.Timeout = user.RequestDeadline(r.FiledAt) }, true},
		{"open past user.RequestTimeout", func(r *apphostapi.CustomRequest) {
			r.Timeout = astral.Time(r.FiledAt.Time().Add(user.RequestTimeout + time.Second))
		}, false},
		{"timeout at FiledAt", func(r *apphostapi.CustomRequest) { r.Timeout = r.FiledAt }, false},
		{"level outside the two", func(r *apphostapi.CustomRequest) { r.Approver = "privileged" }, false},
		{"zero app", func(r *apphostapi.CustomRequest) { r.App = &astral.Identity{} }, false},
		{"zero filer", func(r *apphostapi.CustomRequest) { r.FiledBy = &astral.Identity{} }, false},
	} {
		r := *body
		c.edit(&r)
		if got := k.Valid(&r); got != c.valid {
			t.Errorf("%s: valid = %v, want %v", c.name, got, c.valid)
		}
	}
	if k.Valid(&apphostapi.RegisterIdentityRequest{}) {
		t.Error("a registration body is a valid app request")
	}
}

// TestCustomRequestSignerFollowsLevel: an approval with no signer named is
// signed with the node key for a request of level manage_swarm and with the
// user key for one of level user and for anything else.
func TestCustomRequestSignerFollowsLevel(t *testing.T) {
	host, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	for _, c := range []struct {
		name string
		req  astral.Object
		want usermod.AnswerSigner
	}{
		{"level user", customRequestFiledBy(host, app, apphostapi.ApproverUser), usermod.AnswerAsUser},
		{"level manage_swarm", customRequestFiledBy(host, app, apphostapi.ApproverManageSwarm), usermod.AnswerAsNode},
		{"no request", nil, usermod.AnswerAsUser},
		{"a request without body", &apphostapi.SignedCustomRequest{}, usermod.AnswerAsUser},
	} {
		if got := customRequestSigner(c.req); got != c.want {
			t.Errorf("%s: signer %q, want %q", c.name, got, c.want)
		}
	}
}

// TestCustomResultAdmission: the result of an app request waits for the
// request and the answer it names, and enters when its host filed the request
// and its verdict matches an answer of the request; any other result never
// enters. Its Ends names the request.
func TestCustomResultAdmission(t *testing.T) {
	swarmUser, host, approver := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	req := customRequestFiledBy(host, astral.GenerateIdentity(), apphostapi.ApproverManageSwarm)
	other := customRequestFiledBy(host, astral.GenerateIdentity(), apphostapi.ApproverManageSwarm)
	reqID, otherID := entryID(t, req), entryID(t, other)
	approval, decline := idApproval(approver, reqID), idDecline(approver, reqID)
	approvalID, declineID := entryID(t, approval), entryID(t, decline)
	otherApproval := idApproval(approver, otherID)
	registration := registrationFiledBy(host)
	set := newEntrySet(t, req, other, approval, decline, otherApproval, registration)

	for _, c := range []struct {
		name   string
		result astral.Object
		want   usermod.SwarmVerdict
	}{
		{"approved by an approval", resultOf(host, reqID, approvalID, apphostapi.CustomApproved), usermod.SwarmAccept},
		{"declined by a decline", resultOf(host, reqID, declineID, apphostapi.CustomDeclined), usermod.SwarmAccept},
		{"the request missing", resultOf(host, entryID(t, customRequestFiledBy(host, host, apphostapi.ApproverUser)), approvalID, apphostapi.CustomApproved), usermod.SwarmNotYet},
		{"the answer missing", resultOf(host, reqID, entryID(t, idApproval(swarmUser, reqID)), apphostapi.CustomApproved), usermod.SwarmNotYet},
		{"a host that did not file it", resultOf(approver, reqID, approvalID, apphostapi.CustomApproved), usermod.SwarmReject},
		{"approved by a decline", resultOf(host, reqID, declineID, apphostapi.CustomApproved), usermod.SwarmReject},
		{"declined by an approval", resultOf(host, reqID, approvalID, apphostapi.CustomDeclined), usermod.SwarmReject},
		{"an answer of another request", resultOf(host, reqID, entryID(t, otherApproval), apphostapi.CustomApproved), usermod.SwarmReject},
		{"a request of another kind", resultOf(host, entryID(t, registration), approvalID, apphostapi.CustomApproved), usermod.SwarmReject},
		{"an answer that is a request", resultOf(host, reqID, otherID, apphostapi.CustomApproved), usermod.SwarmReject},
		{"a verdict outside the two", resultOf(host, reqID, approvalID, "maybe"), usermod.SwarmReject},
		{"no request named", resultOf(host, nil, approvalID, apphostapi.CustomApproved), usermod.SwarmReject},
		{"no answer named", resultOf(host, reqID, nil, apphostapi.CustomApproved), usermod.SwarmReject},
		{"no body", &apphostapi.SignedCustomRequestResult{}, usermod.SwarmReject},
	} {
		if got := customResultKind.Admit(set, swarmUser, c.result); got != c.want {
			t.Errorf("%s: verdict %v, want %v", c.name, got, c.want)
		}
	}

	result := resultOf(host, reqID, approvalID, apphostapi.CustomApproved)
	if got := customResultKind.Ends(result); !got.IsEqual(reqID) {
		t.Errorf("Ends = %v, want the request %v", got, reqID)
	}
	if got := customResultKind.Ends(&apphostapi.SignedCustomRequestResult{}); got != nil {
		t.Errorf("Ends of a result without body = %v, want nil", got)
	}
	if s := customResultKind.Signing(result); !s.Signer.IsEqual(host) || s.Body != result.CustomRequestResult {
		t.Errorf("signing %+v; want the host's signature on the body", s)
	}
}

// TestCustomResultUserLevelNeedsUserIssuer: a result of a request of level
// user enters only on an answer the swarm's user issued, an approval or a
// decline; a node's answer of it, a ManageSwarmAction holder's included, never
// enters. A request of level manage_swarm takes a node's answer.
func TestCustomResultUserLevelNeedsUserIssuer(t *testing.T) {
	swarmUser, host, node := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	userLevel := customRequestFiledBy(host, astral.GenerateIdentity(), apphostapi.ApproverUser)
	id := entryID(t, userLevel)
	byUser, byNode := idApproval(swarmUser, id), idApproval(node, id)
	userDecline, nodeDecline := idDecline(swarmUser, id), idDecline(node, id)
	set := newEntrySet(t, userLevel, byUser, byNode, userDecline, nodeDecline)

	for _, c := range []struct {
		name   string
		answer astral.Object
		v      apphostapi.CustomVerdict
		want   usermod.SwarmVerdict
	}{
		{"the user's approval", byUser, apphostapi.CustomApproved, usermod.SwarmAccept},
		{"the user's decline", userDecline, apphostapi.CustomDeclined, usermod.SwarmAccept},
		{"a node's approval", byNode, apphostapi.CustomApproved, usermod.SwarmReject},
		{"a node's decline", nodeDecline, apphostapi.CustomDeclined, usermod.SwarmReject},
	} {
		result := resultOf(host, id, entryID(t, c.answer), c.v)
		if got := customResultKind.Admit(set, swarmUser, result); got != c.want {
			t.Errorf("%s: verdict %v, want %v", c.name, got, c.want)
		}
	}

	swarmLevel := customRequestFiledBy(host, astral.GenerateIdentity(), apphostapi.ApproverManageSwarm)
	swarmID := entryID(t, swarmLevel)
	nodeApproval := idApproval(node, swarmID)
	set = newEntrySet(t, swarmLevel, nodeApproval)
	if got := customResultKind.Admit(set, swarmUser, resultOf(host, swarmID, entryID(t, nodeApproval), apphostapi.CustomApproved)); got != usermod.SwarmAccept {
		t.Errorf("a node's approval of a manage_swarm request: verdict %v, want accept", got)
	}
}
