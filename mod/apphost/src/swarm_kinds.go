package apphost

import (
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

var _ usermod.SwarmKindProvider = &Module{}

// SwarmKinds returns the request kinds this module owns: an app's
// registration request.
func (mod *Module) SwarmKinds() []usermod.SwarmKind {
	return []usermod.SwarmKind{registrationKind}
}

// SwarmResultKinds returns no kind: the app's hosted_app contract, a
// contract, ends a registration.
func (mod *Module) SwarmResultKinds() []usermod.SwarmResultKind {
	return nil
}

// AnswerKinds returns how AnswerAs approves a registration request.
//
// why a method value: the user module reads it during its LoadDependencies,
// which runs alongside this module's, and approveAppRegistration reads Auth
// and User only when it is called.
func (mod *Module) AnswerKinds() map[string]usermod.AnswerKind {
	return map[string]usermod.AnswerKind{
		apphostapi.SignedRegisterIdentityRequest{}.ObjectType(): {
			Action: appRegistrationAction,
			// why the node key by default: the host's Approval is the answer
			// of today (c7_default).
			Signer:  func(astral.Object) usermod.AnswerSigner { return usermod.AnswerAsNode },
			Approve: mod.approveAppRegistration,
		},
	}
}

// registrationKind is an app's registration request, which its host files and
// signs, and which the hosted_app contract from the host to the app ends.
var registrationKind = usermod.SwarmKind{
	Type: apphostapi.SignedRegisterIdentityRequest{}.ObjectType(),
	Signing: func(obj astral.Object) usermod.SwarmSigning {
		e, _ := obj.(*apphostapi.SignedRegisterIdentityRequest)
		if e.IsNil() {
			return usermod.SwarmSigning{}
		}
		return usermod.SwarmSigning{Signer: e.FiledBy, Sig: e.FiledBySig, Body: e.RegisterIdentityRequest}
	},
	Valid: func(body crypto.SignableTextObject) bool {
		r, ok := body.(*apphostapi.RegisterIdentityRequest)
		return ok && user.ValidRequestTimeout(r.FiledAt, r.Timeout)
	},
	Window: func(body crypto.SignableTextObject) (time.Time, time.Time) {
		r := body.(*apphostapi.RegisterIdentityRequest)
		return r.FiledAt.Time(), r.Timeout.Time()
	},
	// why the filer as issuer: the app is not known when the host files the
	// request, and the host issues the app's hosted_app contract.
	Parties: func(body crypto.SignableTextObject) (*astral.Identity, *astral.Identity) {
		return nil, body.(*apphostapi.RegisterIdentityRequest).FiledBy
	},
	Result: usermod.ResultContract,
}
