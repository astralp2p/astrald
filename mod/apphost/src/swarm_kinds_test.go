package apphost

import (
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// TestRegistrationKindDescribesTheRequest: the registration kind is the
// request the host signs. It reads the host's signature on the body and the
// window of the body, names the host as the subject of its result, a
// contract, and no issuer, and refuses a body open past user.RequestTimeout.
// A module with no dependencies set provides it, the app request kind second
// and the result of an app request as its one result kind.
func TestRegistrationKindDescribesTheRequest(t *testing.T) {
	var mod Module
	kinds, results := mod.SwarmKinds(), mod.SwarmResultKinds()
	if len(kinds) != 2 || kinds[1].Type != (apphostapi.SignedCustomRequest{}).ObjectType() ||
		len(results) != 1 || results[0].Type != (apphostapi.SignedCustomRequestResult{}).ObjectType() {
		t.Fatalf("kinds %v, result kinds %v; want the registration and the app request, and the app request's result", kinds, results)
	}
	k := kinds[0]
	if k.Type != (apphostapi.SignedRegisterIdentityRequest{}).ObjectType() || k.Result != usermod.ResultContract {
		t.Fatalf("kind %v ended by %v; want the registration request ended by a contract", k.Type, k.Result)
	}

	host := astral.GenerateIdentity()
	req := registrationFiledBy(host)
	req.FiledBySig = &crypto.Signature{Scheme: crypto.SchemeASN1, Data: astral.Bytes16("sig")}
	s := k.Signing(req)
	if !s.Signer.IsEqual(host) || s.Sig != req.FiledBySig || s.Body != req.RegisterIdentityRequest {
		t.Fatalf("signing %+v; want the host's signature on the body", s)
	}
	if s := k.Signing(&apphostapi.SignedRegisterIdentityRequest{}); s != (usermod.SwarmSigning{}) {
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
	tooLong.Timeout = astral.Time(tooLong.FiledAt.Time().Add(user.RequestTimeout + time.Second))
	if k.Valid(&tooLong) {
		t.Error("a registration open past user.RequestTimeout is valid")
	}
}
