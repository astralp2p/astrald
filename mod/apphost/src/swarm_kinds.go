package apphost

import (
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

var _ usermod.SwarmKindProvider = &Module{}

// SwarmKinds returns the request kinds this module owns: an app's
// registration request and an app's AppRequest.
func (mod *Module) SwarmKinds() []usermod.SwarmKind {
	return []usermod.SwarmKind{registrationKind, appRequestKind}
}

// SwarmResultKinds returns no kind: the app's RelayFor contract, a contract,
// ends a registration, and nothing ends an AppRequest.
func (mod *Module) SwarmResultKinds() []usermod.SwarmResultKind {
	return nil
}

// AnswerKinds returns how AnswerAs approves a registration request and an
// AppRequest.
//
// why a method value: the user module reads it during its LoadDependencies,
// which runs alongside this module's, and the approve functions read Auth
// and User only when they are called.
func (mod *Module) AnswerKinds() map[string]usermod.AnswerKind {
	return map[string]usermod.AnswerKind{
		apphost.SignedRegisterIdentityRequest{}.ObjectType(): {
			Action:  appRegistrationAction,
			Approve: mod.approveAppRegistration,
		},
		apphost.SignedAppRequest{}.ObjectType(): {
			Action:  appRequestAction,
			Approve: mod.approveAppRequest,
		},
	}
}

// registrationKind is an app's registration request, which its host files and
// signs, and which the app's RelayFor contract to the host ends.
var registrationKind = usermod.SwarmKind{
	Type: apphost.SignedRegisterIdentityRequest{}.ObjectType(),
	Signing: func(obj astral.Object) usermod.SwarmSigning {
		e, _ := obj.(*apphost.SignedRegisterIdentityRequest)
		if e.IsNil() {
			return usermod.SwarmSigning{}
		}
		return usermod.SwarmSigning{Signer: e.FiledBy, Sig: e.FiledBySig, Body: e.RegisterIdentityRequest}
	},
	Valid: func(body crypto.SignableTextObject) bool {
		r, ok := body.(*apphost.RegisterIdentityRequest)
		return ok && user.ValidRequestTimeout(r.FiledAt, r.Timeout)
	},
	Window: func(body crypto.SignableTextObject) (time.Time, time.Time) {
		r := body.(*apphost.RegisterIdentityRequest)
		return r.FiledAt.Time(), r.Timeout.Time()
	},
	// why the filer: the app's RelayFor contract names its host as subject.
	Parties: func(body crypto.SignableTextObject) (*astral.Identity, *astral.Identity) {
		return body.(*apphost.RegisterIdentityRequest).FiledBy, nil
	},
	Result: usermod.ResultContract,
}

// appRequestKind is an app's AppRequest, which the app's host files and signs
// with the app's key.
//
// why the app anchor: the app is no member, so the request rests on the
// RelayFor contract it issued to a member.
// why ResultEntry with no result kind: answers never end an AppRequest, and no
// SwarmResultKind names it, so nothing does; its status is open until
// Timeout, then expired.
var appRequestKind = usermod.SwarmKind{
	Type: apphost.SignedAppRequest{}.ObjectType(),
	Signing: func(obj astral.Object) usermod.SwarmSigning {
		e, _ := obj.(*apphost.SignedAppRequest)
		if e.IsNil() {
			return usermod.SwarmSigning{}
		}
		return usermod.SwarmSigning{Signer: e.FiledBy, Sig: e.FiledBySig, Body: e.AppRequest}
	},
	Valid: func(body crypto.SignableTextObject) bool {
		r, ok := body.(*apphost.AppRequest)
		return ok && r.ValidBody()
	},
	Window: func(body crypto.SignableTextObject) (time.Time, time.Time) {
		r := body.(*apphost.AppRequest)
		return r.FiledAt.Time(), r.Timeout.Time()
	},
	Parties: func(crypto.SignableTextObject) (*astral.Identity, *astral.Identity) {
		return nil, nil
	},
	Result: usermod.ResultEntry,
	Anchor: usermod.AnchorApp,
}

// appRequestAction returns the action actor needs to answer an AppRequest.
func appRequestAction(actor *astral.Identity, _ *astral.ObjectID) auth.ActionObject {
	return &user.ManageSwarmAction{Action: auth.NewAction(actor)}
}

// approveAppRequest returns this node's Approval of the AppRequest id: the one
// the set holds, else a new one signed by the node key. It answers ErrNoPower
// when auth does not allow this node to manage the swarm.
//
// why the node's power too: apps see an Approval only when its issuer may
// manage the swarm, and this node is the issuer whoever calls.
func (mod *Module) approveAppRequest(ctx *astral.Context, id *astral.ObjectID, _ astral.Object) ([]astral.Object, error) {
	if !mod.Auth.Authorize(ctx, appRequestAction(mod.node.Identity(), id)) {
		return nil, usermod.ErrNoPower
	}
	a, err := mod.User.NodeApproval(ctx, id)
	if err != nil {
		return nil, err
	}
	return []astral.Object{a}, nil
}
