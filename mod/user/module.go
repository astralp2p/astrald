package user

import (
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

const ModuleName = "user"
const DBPrefix = "users__"

// UserKeyPath is the BIP-32 path user.bootstrap derives the user's key along.
//
// why the Coldcard path: one seed derives one user on a Coldcard and in
// software.
const UserKeyPath = "m/1791'/0'/0'/0/0"

// DefaultContractValidity is the validity of the claim membership that
// user.bootstrap signs, and of the membership that answers a join request,
// counted from its FiledAt.
const DefaultContractValidity = 365 * 24 * time.Hour

type Module interface {
	// Ready returns a channel that is closed once the module has applied the
	// initial active contract and is fully initialized.
	Ready() <-chan struct{}
	Identity() *astral.Identity
	// LocalSwarm returns the identities of swarm members reachable on this
	// device, excluding remote-only members.
	LocalSwarm() (list []*astral.Identity)
	// IsSwarmMember reports whether id is a current member of the local swarm.
	// It reports false on an unclaimed node and when the swarm cannot be read.
	IsSwarmMember(id *astral.Identity) bool
	// WasSwarmMember reports whether SwarmState holds a membership of id in the
	// swarm of the current user, one that expired or whose node was expelled
	// included.
	// why public: SwarmState may still hold app groups of a former user's swarm,
	// which mod/apphost leaves out.
	WasSwarmMember(id *astral.Identity) bool
	// PushToSiblings sends obj to every linked sibling, each push on its own
	// and bounded; delivery is best-effort.
	PushToSiblings(ctx *astral.Context, obj astral.Object)
	// Expel permanently bans nodeID from the swarm. Only the active contract's
	// issuer may expel and the ban is irreversible.
	Expel(ctx *astral.Context, nodeID *astral.Identity) (*user.SignedExpulsion, error)
	// WasOwned reports whether a user contract has been active on this node,
	// including one that has since expired or been expelled.
	WasOwned() bool
	// AddSwarmReactor attaches r under name to the loop that runs every
	// reactor over SwarmState. The module that owns the domain of r attaches
	// it in its LoadDependencies. A name already attached keeps its first
	// reactor.
	AddSwarmReactor(name string, r SwarmReactor)
	// SwarmAdd adds obj to SwarmState and returns its ID. It blocks until
	// Ready or ctx ends. Adding an entry the set holds is a no-op. An entry
	// the set refuses, or cannot anchor yet, returns an error.
	SwarmAdd(ctx *astral.Context, obj astral.Object) (*astral.ObjectID, error)
	// SwarmAwait blocks until the request req in SwarmState has a result or
	// ctx ends, and returns the result: the SignedContract or SignedExpulsion
	// that answers req, or the entry of a SwarmResultKind that ends it, once
	// its effects, such as the contract in the auth index, are applied. It
	// blocks until Ready first. It passes progress every other answer to req,
	// an Approval, a Decline, a proposal or a signature on one, in insertion
	// order; a nil progress reports nothing. A request whose Timeout passes
	// with no result returns ErrRequestExpired. A request the set does not
	// hold returns an error.
	//
	// note: a Decline does not end the wait.
	// note: a contract or an expulsion is matched by its RequestID and its
	// Subject, and, for a ContractRequest filed for another identity, by its
	// Issuer, which must be the filer. A result of a SwarmResultKind is
	// matched by its kind's Ends. Any two parties can sign a contract that
	// names req, so a caller still checks the result against the request
	// before it acts on it.
	SwarmAwait(ctx *astral.Context, req *astral.ObjectID, progress func(answer astral.Object)) (astral.Object, error)
	// SwarmEach calls fn for every SwarmState entry in insertion order until
	// fn returns false. It blocks until Ready or ctx ends. fn must not modify
	// an entry.
	// why public: apphost.register finds the open registration request that a
	// repeated call re-attaches to.
	SwarmEach(ctx *astral.Context, fn func(id *astral.ObjectID, obj astral.Object) bool) error
	// SwarmGet returns the SwarmState entry with the ID if the set holds it.
	// The caller must not modify it.
	// why public: the hosting node's approval clause in mod/apphost reads who
	// filed a registration request.
	SwarmGet(id *astral.ObjectID) (astral.Object, bool)
	// AnswerAs answers the request with the entry ID id as signer: it
	// approves the request when approve is true and declines it otherwise. It
	// returns the entries that carry the answer, the answer first, and adds
	// none of them: user.answer_request adds them, and a SwarmReactor returns
	// them.
	//
	// Either answer needs the answer action of the request's kind for signer,
	// from the user module or the SwarmKindProvider that owns the kind;
	// without it AnswerAs returns ErrNoPower, and for a kind with no answer
	// kind ErrNotAnswerable. The signer's key signs the answer, and a key this
	// node does not hold or bind returns an error that writes nothing. A
	// ContractRequest is the exception in part: this node proposes its link
	// and signs the proposal, and the signer issues the link. An expired
	// request returns ErrRequestExpired, and a request filed later than now
	// ErrRequestFromFuture. A repeated answer returns the entries of the first.
	//
	// why one function: user.answer_request and the reactors that answer on
	// their own write the same entries for the same request.
	AnswerAs(ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, approve bool) ([]astral.Object, error)
	// ApproveWithContract returns the entries that approve the request id as
	// signer with a contract from signer to c.Subject that carries c.Clauses:
	// signer's Approval, this node's proposal of the contract, and signer's
	// signature on it. It sets the other fields of the contract itself, adds no
	// entry, and returns the entries of an earlier approval when the set holds
	// them. The subject's signature completes the contract.
	//
	// note: it checks no power; an AnswerKind calls it from Approve, once
	// AnswerAs has checked the action for signer.
	ApproveWithContract(ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, c *auth.Contract) ([]astral.Object, error)
}
