package swarmstate

import (
	"slices"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// Result is the kind of entry that ends a request.
type Result int

const (
	// ResultContract is a SignedContract that names the request and its
	// parties.
	ResultContract Result = iota
	// ResultExpulsion is a SignedExpulsion that names the request and its
	// subject.
	ResultExpulsion
	// ResultEntry is an entry of a ResultKind whose Ends names the request.
	ResultEntry
)

// Anchor is what a request's signer must be in the set.
type Anchor int

const (
	// AnchorMember is a member.
	AnchorMember Anchor = iota
	// AnchorApp is an app a member hosts: the signer issued a RelayFor
	// contract to a member.
	AnchorApp
)

// RequestKind is one kind of request: how the set reads its signature, checks
// its body, and matches its result.
type RequestKind struct {
	// Signing returns the signer, the signature and the signed body of a
	// request of the kind, and the zero Signing when it has no body.
	Signing func(signed astral.Object) Signing
	// Valid reports whether the body's own bytes are well formed.
	Valid func(body crypto.SignableTextObject) bool
	// Window returns the FiledAt and the Timeout of the body.
	Window func(body crypto.SignableTextObject) (filedAt, timeout time.Time)
	// Parties returns the Subject a result names, and the Issuer it names, or
	// nil when any issuer may.
	Parties func(body crypto.SignableTextObject) (subject, issuer *astral.Identity)
	// Result is the kind of entry that ends a request of the kind.
	Result Result
	// Anchor is what the signer must be in the set before the request is
	// admitted.
	Anchor Anchor
}

// ResultKind is one kind of result entry a module owns. It ends a request of
// a RequestKind whose Result is ResultEntry.
//
// note: a result carries no power; contracts and expulsions are the results
// that do, and their rules stay fixed in this package.
type ResultKind struct {
	// Signing returns the signer, the signature and the signed body of a
	// result of the kind, and the zero Signing when it has no body.
	Signing func(signed astral.Object) Signing
	// Admit decides a result whose signer is the user or a member. It reads
	// only the result, the set and the swarm's user.
	Admit func(set View, swarmUser *astral.Identity, result astral.Object) Verdict
	// Ends returns the entry ID of the request the result ends, or nil.
	Ends func(result astral.Object) *astral.ObjectID
}

// Kinds is the kind table: the request and result kinds the set admits, by
// the object type of their signed entry.
//
// note: the answers (Approval, Decline), proposals, contract signatures,
// contracts and expulsions are not in the table; their rules are fixed in
// this package.
type Kinds struct {
	Requests map[string]RequestKind
	Results  map[string]ResultKind
}

// fixedKinds are the object types whose rules are fixed in this package.
var fixedKinds = []string{
	(&auth.SignedContract{}).ObjectType(),
	(&user.SignedExpulsion{}).ObjectType(),
	(&user.SignedApproval{}).ObjectType(),
	(&user.SignedDecline{}).ObjectType(),
	(&user.SignedContractProposal{}).ObjectType(),
	(&user.ContractSignature{}).ObjectType(),
}

// Names returns the object types of every kind the set admits, the fixed
// ones included, sorted and without duplicates. They are the names of the
// kind folders of the set (Name).
//
// why sorted: the table is built from modules in map order, and every node
// with the same modules lists the same folders in the same order.
func (k Kinds) Names() []string {
	names := slices.Clone(fixedKinds)
	for t := range k.Requests {
		names = append(names, t)
	}
	for t := range k.Results {
		names = append(names, t)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// Known reports whether the set admits entries of the object type.
func (k Kinds) Known(objectType string) bool {
	_, request := k.Requests[objectType]
	_, result := k.Results[objectType]
	return request || result || slices.Contains(fixedKinds, objectType)
}

// requestOf returns the request obj with the ID id, or nil when obj is not a
// request of a kind in the table or has no body.
func (k Kinds) requestOf(id *astral.ObjectID, obj astral.Object) *request {
	if obj == nil {
		return nil
	}
	kind, ok := k.Requests[obj.ObjectType()]
	if !ok {
		return nil
	}
	body := kind.Signing(obj).Body
	if body == nil {
		return nil
	}
	filedAt, timeout := kind.Window(body)
	subject, issuer := kind.Parties(body)
	return &request{id: id, filedAt: filedAt, timeout: timeout, subject: subject, issuer: issuer, result: kind.Result}
}

// requestIDOf returns the RequestID a contract, an expulsion or a result of a
// kind in the table names, or nil.
func (k Kinds) requestIDOf(obj astral.Object) *astral.ObjectID {
	switch e := obj.(type) {
	case *auth.SignedContract:
		if !e.IsNil() {
			return e.RequestID
		}
		return nil
	case *user.SignedExpulsion:
		if !e.IsNil() {
			return e.RequestID
		}
		return nil
	}
	if kind, ok := k.Results[obj.ObjectType()]; ok {
		return kind.Ends(obj)
	}
	return nil
}
