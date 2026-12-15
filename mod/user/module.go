package user

import (
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

const ModuleName = "user"
const DBPrefix = "users__"

// UserKeyPath is the BIP-32 path user.bootstrap derives the user's key along.
//
// why the Coldcard path: one seed derives one user on a Coldcard and in
// software (operator decision, 2026-10-21).
const UserKeyPath = "m/1791'/0'/0'/0/0"

// DefaultContractValidity is the validity of the claim contracts that
// user.bootstrap signs, and of the membership that answers a join request,
// counted from its FiledAt.
const DefaultContractValidity = 365 * 24 * time.Hour

type Module interface {
	// Ready returns a channel that is closed once the module has applied the
	// initial active contract and is fully initialized.
	Ready() <-chan struct{}
	// Identity returns the swarm's user: the root issuer of the chain of this
	// node's active contract, or nil when the node has none.
	Identity() *astral.Identity
	// LocalSwarm returns the identities of swarm members reachable on this
	// device, excluding remote-only members.
	LocalSwarm() (list []*astral.Identity)
	// IsSwarmMember reports whether id is a current member of the local swarm.
	// It reports false on an unclaimed node and when the swarm cannot be read.
	IsSwarmMember(id *astral.Identity) bool
	// HeldMembership reports whether SwarmState holds a Membership to id that
	// rests on the user of this node, issued by the user or by a
	// ManageSwarmAction holder, in force or not, expelled or not: the
	// admission anchor of SwarmState. It reports false on an unclaimed node.
	//
	// why beside IsSwarmMember: a node that held a Membership stays an anchor
	// after it expires or is expelled, and the auth index refuses a hosted_app
	// contract issued to such a node as to a member.
	HeldMembership(id *astral.Identity) bool
	// Holds reports whether id holds action, a management permit
	// (mod.user.manage_swarm_action or mod.user.manage_user_data_action): an
	// active management contract of action to id, id a member of the local
	// swarm and not expelled, its issuer the user or a ManageSwarmAction
	// holder at read, at most three node-issued links from the user. It
	// reports false on an unclaimed node, for any other action, and while the
	// swarm cannot be read (IsSwarmMember).
	//
	// why the management permits are never asked for themselves: the handler
	// of a concrete action asks whether its actor holds one (operator,
	// 2026-12-14).
	Holds(id *astral.Identity, action string) bool
	// PushToSiblings sends obj to every linked sibling, each push on its own
	// and bounded; delivery is best-effort.
	PushToSiblings(ctx *astral.Context, obj astral.Object)
	// Expel permanently bans nodeID from the swarm. Only the swarm's user
	// (Identity) signs a ban (a ManageSwarm holder's expel: pending operator
	// decision), and the ban is irreversible.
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
	// AnswerAs answers the request with the entry ID id for actor: it
	// approves the request when approve is true and declines it otherwise,
	// with the key as names. It returns the entries that carry the answer,
	// the answer first, and adds none of them: user.answer_request adds them,
	// and a SwarmReactor returns them.
	//
	// Either answer needs the answer action of the request's kind for actor,
	// from the user module or the SwarmKindProvider that owns the kind;
	// without it AnswerAs returns ErrNoPower, and for a kind with no answer
	// kind ErrNotAnswerable. The appointed manager holds the answer action of
	// every kind on a query from this node, so it may ask this node for the
	// user key's signature (c7_reversal).
	//
	// AnswerAsDefault signs an approval with the kind's own signer
	// (AnswerKind.Signer) and a decline with the node key, and asks nothing
	// beyond the kind action (c7_default). AnswerAsNode on a kind whose
	// approval the user key signs, such as a join or an expulsion, returns
	// ErrNoPower. A named AnswerAsUser needs the actor to be the user, the
	// appointed manager on a query from this node, or a caller that may sign
	// with the user key (crypto's AuthorizeSigner), else ErrNoPower
	// (c7_asuser_gate). Any other value returns ErrInvalidSigner. A decline is
	// a Decline signed by that key.
	//
	// A kind whose approval this node signs returns ErrNoPower too when the
	// action is not the signer's, such as an app registration. A contract
	// request this node filed is the exception: this node approves it when it
	// holds ManageSwarmAction and may issue each permit. With AnswerAsUser,
	// the user issues the link that answers a contract request, the one this
	// node filed included, and the action must be the user's
	// (c7_contract_user, c7_writecheck). An expired request
	// returns ErrRequestExpired, and a request filed later than now
	// ErrRequestFromFuture. A repeated answer returns the entries of the
	// first. Refusals write nothing.
	//
	// why one function: user.answer_request and the reactors that answer on
	// their own write the same entries for the same request.
	AnswerAs(ctx *astral.Context, actor *astral.Identity, id *astral.ObjectID, approve bool, as AnswerSigner) ([]astral.Object, error)
	// Approval returns the Approval of the request id signed by the key as
	// names: the one SwarmState holds, else a new one. AnswerAsDefault and
	// AnswerAsNode name the node key, AnswerAsUser the user key, held or bound.
	// It adds nothing, and checks no power.
	//
	// why public: the AnswerKind of a SwarmKindProvider approves with it, and
	// the lookup keeps a second Approval out, since an ASN.1 signature is
	// randomized.
	Approval(ctx *astral.Context, as AnswerSigner, id *astral.ObjectID) (*user.SignedApproval, error)
}

// AnswerSigner names the key an answer is signed with: the value of the as
// argument of user.answer_request.
type AnswerSigner string

const (
	// AnswerAsDefault signs with the kind's own signer, and a decline with
	// the node key (c7_default).
	AnswerAsDefault AnswerSigner = ""
	// AnswerAsNode signs with the node key.
	AnswerAsNode AnswerSigner = user.AnswerAsNode
	// AnswerAsUser signs with the user key, held or bound.
	AnswerAsUser AnswerSigner = user.AnswerAsUser
)

// Valid reports whether s is one of the three signers.
func (s AnswerSigner) Valid() bool {
	switch s {
	case AnswerAsDefault, AnswerAsNode, AnswerAsUser:
		return true
	}
	return false
}
