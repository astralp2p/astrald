package user

import (
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/astral"
)

// SwarmKindProvider is a module that owns SwarmState kinds. The user module
// finds every loaded provider in its LoadDependencies and adds its kinds to
// the kind table, which admission, request listings and AnswerAs read. An
// entry of a kind no loaded module owns is not admitted yet.
//
// The user module's own kinds win: a kind whose Type the user module owns, or
// that another provider claims too, is dropped and logged.
//
// note: LoadDependencies runs concurrently across modules, so the methods
// return only static descriptors and method values, and read no field that
// the provider's own LoadDependencies sets.
// Design: https://wiki.satforge.dev/doc/swarmstate-let-modules-register-their-own-entry-kinds-design-3O9mqu4Rvm
type SwarmKindProvider interface {
	// SwarmKinds returns the request kinds the module owns.
	SwarmKinds() []SwarmKind
	// SwarmResultKinds returns the result kinds the module owns, or nil.
	SwarmResultKinds() []SwarmResultKind
	// AnswerKinds returns how AnswerAs answers each request kind the module
	// owns, by the object type of the signed request.
	AnswerKinds() map[string]AnswerKind
}

// SwarmKind is one kind of request a module owns.
type SwarmKind struct {
	// Type is the object type of the signed request, and the name of its kind
	// folder.
	Type string
	// Signing returns the signer, the signature and the signed body of a
	// request of the kind, and the zero SwarmSigning when it has no body. The
	// user module verifies the signature.
	Signing func(signed astral.Object) SwarmSigning
	// Valid reports whether the body's own bytes are well formed. It checks
	// that Timeout is after FiledAt and at most user.RequestTimeout after it.
	Valid func(body crypto.SignableTextObject) bool
	// Window returns the FiledAt and the Timeout of the body.
	Window func(body crypto.SignableTextObject) (filedAt, timeout time.Time)
	// Parties returns the Subject a result names, and the Issuer it names, or
	// nil when any issuer may.
	Parties func(body crypto.SignableTextObject) (subject, issuer *astral.Identity)
	// Result is the kind of entry that ends a request of the kind.
	Result ResultKind
	// Anchor is what the user module requires of the signer before it admits
	// a request of the kind. The zero value is AnchorMember.
	Anchor AnchorKind
}

// AnchorKind is what a request's signer must be in the set.
type AnchorKind int

const (
	// AnchorMember is a swarm member.
	AnchorMember AnchorKind = iota
	// AnchorApp is an app a member hosts: a member issued the signer a
	// hosting contract.
	AnchorApp
)

// ResultKind is the kind of entry that ends a request.
type ResultKind int

const (
	// ResultContract is a contract that names the request and its parties.
	ResultContract ResultKind = iota
	// ResultExpulsion is an expulsion that names the request and its subject.
	ResultExpulsion
	// ResultEntry is an entry of a SwarmResultKind whose Ends names the
	// request.
	ResultEntry
)

// SwarmResultKind is one kind of result entry a module owns. It ends a
// request of a SwarmKind whose Result is ResultEntry. A result carries no
// power.
type SwarmResultKind struct {
	// Type is the object type of the signed result, and the name of its kind
	// folder.
	Type string
	// Signing returns the signer, the signature and the signed body of a
	// result of the kind, and the zero SwarmSigning when it has no body. The
	// user module verifies the signature, and admits a result only when its
	// signer is the swarm's user or a member.
	Signing func(signed astral.Object) SwarmSigning
	// Admit decides a result whose signer the user module admitted. It reads
	// only the result, the set and the swarm's user, never the clock or the
	// local config, and answers SwarmNotYet while an entry it rests on is
	// missing.
	Admit func(set SwarmSet, swarmUser *astral.Identity, result astral.Object) SwarmVerdict
	// Ends returns the entry ID of the request the result ends, or nil.
	//
	// note: a result names no party the user module checks, so Admit checks
	// who may end the request.
	Ends func(result astral.Object) *astral.ObjectID
}

// SwarmSigning is the one signature an entry carries: Sig is the signature of
// Signer on Body.
type SwarmSigning struct {
	Signer *astral.Identity
	Sig    *crypto.Signature
	Body   crypto.SignableTextObject
}

// SwarmVerdict is the answer of a SwarmResultKind's Admit for one entry.
type SwarmVerdict int

const (
	// SwarmAccept stores the entry.
	SwarmAccept SwarmVerdict = iota
	// SwarmNotYet stores nothing: an entry it rests on is not in the set yet.
	SwarmNotYet
	// SwarmReject stores nothing: the entry can never enter the set.
	SwarmReject
)

// SwarmSet is the read side of SwarmState that admission reads.
//
// why no Expelled: admission never reads expulsions, so every node keeps the
// same set whatever order an expulsion arrives in.
type SwarmSet interface {
	// Each calls fn for every entry in insertion order until fn returns false.
	Each(fn func(id *astral.ObjectID, obj astral.Object) bool)
	// Get returns the entry with the ID if the set holds it.
	Get(id *astral.ObjectID) (astral.Object, bool)
}

// AnswerKind is how AnswerAs answers one kind of request.
type AnswerKind struct {
	// Action returns the answer action signer needs to answer the request id.
	Action func(signer *astral.Identity, id *astral.ObjectID) auth.Authorizable
	// Decline returns the action signer needs to decline the request id. A nil
	// Decline asks Action.
	Decline func(signer *astral.Identity, id *astral.ObjectID) auth.Authorizable
	// Approve returns the entries that carry signer's approval of the request
	// id, stored as req, the approval first. It adds none of them, and returns
	// the entries of an earlier approval when the set holds them. A nil
	// Approve approves with a plain Approval by signer.
	//
	// note: AnswerAs has checked the action for signer, so Approve checks only
	// the power its entries need, such as their issuer's.
	Approve func(ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, req astral.Object) ([]astral.Object, error)
}
