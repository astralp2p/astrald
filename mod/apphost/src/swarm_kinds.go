package apphost

import (
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

var _ usermod.SwarmKindProvider = &Module{}

// SwarmKinds returns the request kinds this module owns: an app's
// registration request and an app request.
func (mod *Module) SwarmKinds() []usermod.SwarmKind {
	return []usermod.SwarmKind{registrationKind, customRequestKind}
}

// SwarmResultKinds returns the result of an app request. The app's
// hosted_app contract, a contract, ends a registration.
func (mod *Module) SwarmResultKinds() []usermod.SwarmResultKind {
	return []usermod.SwarmResultKind{customResultKind}
}

// AnswerKinds returns how AnswerAs approves a registration request and an
// app request.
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
		apphostapi.SignedCustomRequest{}.ObjectType(): {
			Action:  customRequestAction,
			Signer:  customRequestSigner,
			Approve: mod.approveCustomRequest,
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

// customRequestKind is an app request, which its host files and signs for the
// app, and which the host's result ends (customResultKind).
var customRequestKind = usermod.SwarmKind{
	Type: apphostapi.SignedCustomRequest{}.ObjectType(),
	Signing: func(obj astral.Object) usermod.SwarmSigning {
		e, _ := obj.(*apphostapi.SignedCustomRequest)
		if e.IsNil() {
			return usermod.SwarmSigning{}
		}
		return usermod.SwarmSigning{Signer: e.FiledBy, Sig: e.FiledBySig, Body: e.CustomRequest}
	},
	Valid: func(body crypto.SignableTextObject) bool {
		r, ok := body.(*apphostapi.CustomRequest)
		return ok && r.ValidBody()
	},
	Window: func(body crypto.SignableTextObject) (time.Time, time.Time) {
		r := body.(*apphostapi.CustomRequest)
		return r.FiledAt.Time(), r.Timeout.Time()
	},
	// note: a result entry names no party; customResultKind's Admit checks
	// that the filer wrote it.
	Parties: func(body crypto.SignableTextObject) (*astral.Identity, *astral.Identity) {
		return body.(*apphostapi.CustomRequest).FiledBy, nil
	},
	Result: usermod.ResultEntry,
}

// customResultKind is the host's result of an app request: it closes the
// request with the answer the host acted on.
var customResultKind = usermod.SwarmResultKind{
	Type: apphostapi.SignedCustomRequestResult{}.ObjectType(),
	Signing: func(obj astral.Object) usermod.SwarmSigning {
		e, _ := obj.(*apphostapi.SignedCustomRequestResult)
		if e.IsNil() {
			return usermod.SwarmSigning{}
		}
		return usermod.SwarmSigning{Signer: e.Host, Sig: e.HostSig, Body: e.CustomRequestResult}
	},
	Admit: admitCustomResult,
	Ends: func(obj astral.Object) *astral.ObjectID {
		e, _ := obj.(*apphostapi.SignedCustomRequestResult)
		if e.IsNil() {
			return nil
		}
		return e.RequestID
	},
}

// admitCustomResult decides the result of an app request. It answers
// SwarmNotYet until the set holds the request and the answer the result
// names, and accepts the result when its Host filed the request, the answer
// names the request, the answer is an Approval for approved or a Decline for
// declined, and, for a request of level user, the swarm's user issued the
// answer. It rejects every other result.
//
// why only the user's issuance is checked: it reads in the entries alone, so
// every node admits a user-level result the same way. Whether a node approver
// held ManageSwarmAction is checked by the host when it acts on the answer,
// since that power is read at a time.
// note: two results of one request both enter, since refusing the second
// would depend on the order they arrive in.
func admitCustomResult(set usermod.SwarmSet, swarmUser *astral.Identity, obj astral.Object) usermod.SwarmVerdict {
	res, _ := obj.(*apphostapi.SignedCustomRequestResult)
	if res.IsNil() || res.RequestID == nil || res.AnswerID == nil || !res.Verdict.IsValid() {
		return usermod.SwarmReject
	}
	entry, ok := set.Get(res.RequestID)
	if !ok {
		return usermod.SwarmNotYet
	}
	req, _ := entry.(*apphostapi.SignedCustomRequest)
	if req.IsNil() || !res.Host.IsEqual(req.FiledBy) {
		return usermod.SwarmReject
	}
	answer, ok := set.Get(res.AnswerID)
	if !ok {
		return usermod.SwarmNotYet
	}
	issuer, named := verdictAnswer(answer, res.Verdict)
	switch {
	case issuer.IsZero() || named == nil || !named.IsEqual(res.RequestID):
		return usermod.SwarmReject
	case req.Approver == apphostapi.ApproverUser && !issuer.IsEqual(swarmUser):
		return usermod.SwarmReject
	}
	return usermod.SwarmAccept
}

// verdictAnswer returns the issuer of answer and the request it names when answer
// is the entry verdict acts on, an Approval for approved or a Decline for
// declined, and nil otherwise.
func verdictAnswer(answer astral.Object, verdict apphostapi.CustomVerdict) (*astral.Identity, *astral.ObjectID) {
	switch a := answer.(type) {
	case *user.SignedApproval:
		if verdict == apphostapi.CustomApproved && !a.IsNil() {
			return a.Issuer, a.RequestID
		}
	case *user.SignedDecline:
		if verdict == apphostapi.CustomDeclined && !a.IsNil() {
			return a.Issuer, a.RequestID
		}
	}
	return nil, nil
}

// customRequestAction returns the action actor needs to answer the app
// request id.
func customRequestAction(actor *astral.Identity, id *astral.ObjectID) auth.ActionObject {
	return &apphostapi.ApproveCustomRequestAction{Action: auth.NewAction(actor), RequestID: id}
}

// customRequestSigner returns the key that signs an approval of req when the
// caller names none: the node key for a request of level manage_swarm, and
// the user key for one of level user and for anything else.
//
// why the user key for anything else: as=node on a kind whose approval the
// user key signs answers "no power", the stricter answer.
func customRequestSigner(req astral.Object) usermod.AnswerSigner {
	r, _ := req.(*apphostapi.SignedCustomRequest)
	if !r.IsNil() && r.Approver == apphostapi.ApproverManageSwarm {
		return usermod.AnswerAsNode
	}
	return usermod.AnswerAsUser
}
