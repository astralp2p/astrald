package auth

import (
	"errors"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/astral"
)

const (
	ModuleName = "auth"
	DBPrefix   = "auth__"
)

// ErrNotAdmitted wraps the refusal of an admitter: IndexContract stored nothing.
var ErrNotAdmitted = errors.New("contract not admitted")

// ContractQueryBuilder finds active signed contracts; filters are cumulative.
type ContractQueryBuilder interface {
	WithIssuer(*astral.Identity) ContractQueryBuilder
	WithSubject(*astral.Identity) ContractQueryBuilder
	WithAction(...astral.Object) ContractQueryBuilder
	Find(*astral.Context) ([]*auth.SignedContract, error)
}

// HasAuthorizers is a module whose handlers the auth module adds in its LoadDependencies.
type HasAuthorizers interface {
	Authorizers() []TypedHandler
}

type Module interface {
	// Authorize reports whether the actor of action may take it. action is a role or an action (auth.ActorOf); any
	// other object is refused.
	Authorize(ctx *astral.Context, action astral.Object) bool

	// AuthorizeIssuer runs the Authorize walk for the issuer of a contract whose subject is the caller, without the
	// external authorities.
	AuthorizeIssuer(ctx *astral.Context, action astral.Object) bool

	// MayIssue reports whether an external authority of the type q.Clause names allows the issue. Without one the answer
	// is no.
	MayIssue(ctx *astral.Context, q *auth.IssueQuestion) bool

	Add(handlers ...TypedHandler)

	// VerifyContract verifies both signatures on a signed contract.
	VerifyContract(sc *auth.SignedContract) error

	// VerifyIssuer verifies only the issuer signature on a signed contract.
	VerifyIssuer(sc *auth.SignedContract) error

	// VerifySubject verifies only the subject signature on a signed contract.
	VerifySubject(sc *auth.SignedContract) error

	// SignIssuer signs the contract with the issuer's private key if needed.
	SignIssuer(ctx *astral.Context, contract *auth.SignedContract) (*crypto.Signature, error)

	// SignSubject signs the contract with the subject's private key if needed.
	SignSubject(ctx *astral.Context, contract *auth.SignedContract) (*crypto.Signature, error)

	// SignContract signs the contract with both issuer and subject private keys if needed.
	SignContract(ctx *astral.Context, contract *auth.SignedContract) error

	// IndexContract verifies and indexes a contract; an admitter's refusal wraps ErrNotAdmitted.
	IndexContract(ctx *astral.Context, contract *auth.SignedContract) error

	// AddAdmitter registers fn to refuse a contract new to the index; fn runs outside the index lock.
	AddAdmitter(fn func(*auth.SignedContract) error)

	// AddVeto registers fn to refuse an identity at every level of a walk; fn answers from memory.
	AddVeto(fn func(actor *astral.Identity) bool)

	// OnContractIndexed registers fn to run, outside the index lock, after a contract new to the index is added.
	OnContractIndexed(fn func(*auth.SignedContract))

	// SignedContracts returns a query builder for finding active signed contracts.
	SignedContracts() ContractQueryBuilder

	// HoldsContract reports whether the index holds an issuer to subject contract for action, active or not.
	HoldsContract(issuer, subject *astral.Identity, action astral.Object) (bool, error)

	// SetAuthorizer persists an external authorizer assignment, replacing every one for the same action and actor.
	SetAuthorizer(ctx *astral.Context, assignment *auth.AuthorizerAssignment) error
}
