package apphost

import (
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

var _ usermod.SwarmKindProvider = &Module{}

// SwarmKinds returns the request kinds this module owns: an app's
// registration request, an app's AppRequest and an app's request to join an
// app group.
func (mod *Module) SwarmKinds() []usermod.SwarmKind {
	return []usermod.SwarmKind{registrationKind, appRequestKind, groupJoinKind}
}

// SwarmResultKinds returns the app group, a record that ends no request. A
// contract ends a registration and a request to join a group, and nothing ends
// an AppRequest.
func (mod *Module) SwarmResultKinds() []usermod.SwarmResultKind {
	return []usermod.SwarmResultKind{appGroupKind}
}

// AnswerKinds returns how AnswerAs approves a registration request, under
// ApproveAppRegistrationAction, and an AppRequest, under SwarmManagerRole:
// each with a plain Approval by the signer. It approves a request to join an
// app group, under SwarmManagerRole too, with the contract of the member.
func (mod *Module) AnswerKinds() map[string]usermod.AnswerKind {
	return map[string]usermod.AnswerKind{
		apphost.SignedRegisterIdentityRequest{}.ObjectType(): {
			Action: func(signer *astral.Identity, id *astral.ObjectID) auth.Authorizable {
				return &apphost.ApproveAppRegistrationAction{Check: auth.NewCheck(signer), RequestID: id}
			},
		},
		apphost.SignedAppRequest{}.ObjectType(): {
			Action: func(signer *astral.Identity, _ *astral.ObjectID) auth.Authorizable {
				return &userapi.SwarmManagerRole{RoleCheck: auth.RoleCheck{Check: auth.NewCheck(signer)}}
			},
		},
		apphost.SignedAppGroupJoinRequest{}.ObjectType(): {
			Action: func(signer *astral.Identity, _ *astral.ObjectID) auth.Authorizable {
				return &userapi.SwarmManagerRole{RoleCheck: auth.RoleCheck{Check: auth.NewCheck(signer)}}
			},
			Approve: mod.approveGroupJoin,
		},
	}
}

// registrationKind is an app's registration request, which its host files and
// signs, and which the host's hosting contract ends.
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
		return ok && userapi.ValidRequestTimeout(r.FiledAt, r.Timeout)
	},
	Window: func(body crypto.SignableTextObject) (time.Time, time.Time) {
		r := body.(*apphost.RegisterIdentityRequest)
		return r.FiledAt.Time(), r.Timeout.Time()
	},
	// why no subject: the app does not exist when the request is filed.
	Parties: func(body crypto.SignableTextObject) (*astral.Identity, *astral.Identity) {
		return nil, body.(*apphost.RegisterIdentityRequest).FiledBy
	},
	Result: usermod.ResultContract,
}

// appRequestKind is an app's AppRequest, which the app's host files and signs
// with the app's key.
//
// why the app anchor: the app is no member, so the request rests on the
// hosting contract a member issued to it.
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

// groupJoinKind is an app's request to join an app group, which the app's host
// files and signs with the app's key, and which a contract to the app ends.
//
// why no issuer: the user or any swarm manager may approve it.
var groupJoinKind = usermod.SwarmKind{
	Type: apphost.SignedAppGroupJoinRequest{}.ObjectType(),
	Signing: func(obj astral.Object) usermod.SwarmSigning {
		e, _ := obj.(*apphost.SignedAppGroupJoinRequest)
		if e.IsNil() {
			return usermod.SwarmSigning{}
		}
		return usermod.SwarmSigning{Signer: e.FiledBy, Sig: e.FiledBySig, Body: e.AppGroupJoinRequest}
	},
	Valid: func(body crypto.SignableTextObject) bool {
		r, ok := body.(*apphost.AppGroupJoinRequest)
		return ok && r.ValidBody()
	},
	Window: func(body crypto.SignableTextObject) (time.Time, time.Time) {
		r := body.(*apphost.AppGroupJoinRequest)
		return r.FiledAt.Time(), r.Timeout.Time()
	},
	Parties: func(body crypto.SignableTextObject) (*astral.Identity, *astral.Identity) {
		return body.(*apphost.AppGroupJoinRequest).FiledBy, nil
	},
	Result: usermod.ResultContract,
	Anchor: usermod.AnchorApp,
}

// appGroupKind is an app group, which the host of its creator signs.
//
// why the hosting contract: a member creates a group only for an app it hosts.
// why SwarmNotYet: the contract may arrive after the group.
var appGroupKind = usermod.SwarmResultKind{
	Type: apphost.SignedAppGroup{}.ObjectType(),
	Signing: func(obj astral.Object) usermod.SwarmSigning {
		e, _ := obj.(*apphost.SignedAppGroup)
		if e.IsNil() {
			return usermod.SwarmSigning{}
		}
		return usermod.SwarmSigning{Signer: e.Host, Sig: e.HostSig, Body: e.AppGroup}
	},
	Admit: func(set usermod.SwarmSet, _ *astral.Identity, result astral.Object) usermod.SwarmVerdict {
		g := result.(*apphost.SignedAppGroup)
		if !g.ValidBody() {
			return usermod.SwarmReject
		}
		verdict := usermod.SwarmNotYet
		set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
			c, ok := obj.(*auth.SignedContract)
			if ok && !c.IsNil() && c.Issuer.IsEqual(g.Host) && c.Subject.IsEqual(g.CreatedBy) &&
				len(c.HasClause(apphost.HostedIdentityRole{}.ObjectType())) > 0 {
				verdict = usermod.SwarmAccept
			}
			return verdict != usermod.SwarmAccept
		})
		return verdict
	},
	Ends: func(astral.Object) *astral.ObjectID { return nil },
}
