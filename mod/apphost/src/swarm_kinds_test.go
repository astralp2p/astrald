package apphost

import (
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/crypto"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// TestRegistrationKindDescribesTheRequest: the registration kind is the
// request the host signs. It reads the host's signature on the body and the
// window of the body, names the host as the subject of its result, a
// contract, and no issuer, and refuses a body open past user.RequestTimeout.
// A module with no dependencies set provides it.
func TestRegistrationKindDescribesTheRequest(t *testing.T) {
	var mod Module
	kinds := mod.SwarmKinds()
	if len(kinds) != 3 || len(mod.SwarmResultKinds()) != 1 {
		t.Fatalf("kinds %v, result kinds %v; want three request kinds and one result kind", kinds, mod.SwarmResultKinds())
	}
	k := kinds[0]
	if k.Type != (apphost.SignedRegisterIdentityRequest{}).ObjectType() || k.Result != usermod.ResultContract || k.Anchor != usermod.AnchorMember {
		t.Fatalf("kind %v ended by %v; want the registration request ended by a contract", k.Type, k.Result)
	}

	host := astral.GenerateIdentity()
	req := registrationFiledBy(host)
	req.FiledBySig = &crypto.Signature{Scheme: crypto.SchemeASN1, Data: astral.Bytes16("sig")}
	s := k.Signing(req)
	if !s.Signer.IsEqual(host) || s.Sig != req.FiledBySig || s.Body != req.RegisterIdentityRequest {
		t.Fatalf("signing %+v; want the host's signature on the body", s)
	}
	if s := k.Signing(&apphost.SignedRegisterIdentityRequest{}); s != (usermod.SwarmSigning{}) {
		t.Errorf("signing of a request without body %+v; want none", s)
	}

	body := req.RegisterIdentityRequest
	if filedAt, timeout := k.Window(body); !filedAt.Equal(body.FiledAt.Time()) || !timeout.Equal(body.Timeout.Time()) {
		t.Errorf("window %v-%v; want %v-%v", filedAt, timeout, body.FiledAt.Time(), body.Timeout.Time())
	}
	if subject, issuer := k.Parties(body); subject != nil || !issuer.IsEqual(host) {
		t.Errorf("parties %v, %v; want no subject and the host as issuer", subject, issuer)
	}
	if !k.Valid(body) {
		t.Error("a registration open for user.RequestTimeout is invalid")
	}
	tooLong := *body
	tooLong.Timeout = astral.Time(tooLong.FiledAt.Time().Add(userapi.RequestTimeout + time.Second))
	if k.Valid(&tooLong) {
		t.Error("a registration open past user.RequestTimeout is valid")
	}
}

// TestAppRequestKindDescribesTheRequest: the AppRequest kind reads the app's
// signature on the body and the window of the body, anchors on the app, is
// ended by no entry, and refuses a body ValidBody refuses.
func TestAppRequestKindDescribesTheRequest(t *testing.T) {
	var mod Module
	k := mod.SwarmKinds()[1]
	if k.Type != (apphost.SignedAppRequest{}).ObjectType() || k.Result != usermod.ResultEntry || k.Anchor != usermod.AnchorApp {
		t.Fatalf("kind %v ended by %v anchored on %v; want the app request, ended by an entry no kind names, anchored on the app", k.Type, k.Result, k.Anchor)
	}

	app, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	req := &apphost.SignedAppRequest{
		AppRequest: apphost.NewAppRequest(app, subject, "play"),
		FiledBySig: &crypto.Signature{Scheme: crypto.SchemeASN1, Data: astral.Bytes16("sig")},
	}
	s := k.Signing(req)
	if !s.Signer.IsEqual(app) || s.Sig != req.FiledBySig || s.Body != req.AppRequest {
		t.Fatalf("signing %+v; want the app's signature on the body", s)
	}
	if s := k.Signing(&apphost.SignedAppRequest{}); s != (usermod.SwarmSigning{}) {
		t.Errorf("signing of a request without body %+v; want none", s)
	}
	if filedAt, timeout := k.Window(req.AppRequest); !filedAt.Equal(req.FiledAt.Time()) || !timeout.Equal(req.Timeout.Time()) {
		t.Errorf("window %v-%v; want %v-%v", filedAt, timeout, req.FiledAt.Time(), req.Timeout.Time())
	}
	if subject, issuer := k.Parties(req.AppRequest); subject != nil || issuer != nil {
		t.Errorf("parties %v, %v; want none", subject, issuer)
	}

	for name, tc := range map[string]struct {
		edit  func(*apphost.AppRequest)
		valid bool
	}{
		"as filed":              {func(*apphost.AppRequest) {}, true},
		"no subject":            {func(r *apphost.AppRequest) { r.Subject = nil }, false},
		"empty intent":          {func(r *apphost.AppRequest) { r.Intent = "" }, false},
		"intent past the limit": {func(r *apphost.AppRequest) { r.Intent = astral.String8(strings.Repeat("a", apphost.MaxAppIntent+1)) }, false},
		"intent with a control": {func(r *apphost.AppRequest) { r.Intent = "a\nb" }, false},
		"open past RequestTimeout": {func(r *apphost.AppRequest) {
			r.Timeout = astral.Time(r.FiledAt.Time().Add(userapi.RequestTimeout + time.Second))
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			body := *req.AppRequest
			tc.edit(&body)
			if got := k.Valid(&body); got != tc.valid {
				t.Errorf("valid %v; want %v", got, tc.valid)
			}
		})
	}
	if k.Valid(registrationFiledBy(app).RegisterIdentityRequest) {
		t.Error("a registration body is valid for the app request kind")
	}
}

// TestAnswerKindsAskTheActionOfTheSigner: an app registration is answered
// under ApproveAppRegistrationAction of the request and an AppRequest under
// SwarmManagerRole, each for the signer, and neither kind approves with a
// function of its own, so AnswerAs writes a plain Approval by the signer. A
// request to join an app group is answered under SwarmManagerRole too, and
// approved with a function of its own.
func TestAnswerKindsAskTheActionOfTheSigner(t *testing.T) {
	var mod Module
	signer, id := astral.GenerateIdentity(), entryID(t, registrationFiledBy(astral.GenerateIdentity()))
	kinds := mod.AnswerKinds()
	registration := kinds[apphost.SignedRegisterIdentityRequest{}.ObjectType()]
	appRequest := kinds[apphost.SignedAppRequest{}.ObjectType()]

	if a, ok := registration.Action(signer, id).(*apphost.ApproveAppRegistrationAction); !ok || !a.Actor().IsEqual(signer) || !a.RequestID.IsEqual(id) {
		t.Errorf("registration action %v; want %v of %v for the signer", a, apphost.ApproveAppRegistrationAction{}.ObjectType(), id)
	}
	if a, ok := appRequest.Action(signer, id).(*userapi.SwarmManagerRole); !ok || !a.Actor().IsEqual(signer) {
		t.Errorf("app request action %v; want %v for the signer", a, userapi.SwarmManagerRole{}.ObjectType())
	}
	groupJoin := kinds[apphost.SignedAppGroupJoinRequest{}.ObjectType()]
	if a, ok := groupJoin.Action(signer, id).(*userapi.SwarmManagerRole); !ok || !a.Actor().IsEqual(signer) {
		t.Errorf("group join action %v; want %v for the signer", a, userapi.SwarmManagerRole{}.ObjectType())
	}
	if len(kinds) != 3 || registration.Approve != nil || appRequest.Approve != nil || groupJoin.Approve == nil {
		t.Errorf("%d answer kinds, approving with %p, %p and %p; want three, the group join alone with a function", len(kinds), registration.Approve, appRequest.Approve, groupJoin.Approve)
	}
}
