package user

import (
	"iter"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/policy"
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

const (
	// MinimalContractLength is the shortest remaining validity of a
	// membership that user.accept_membership accepts.
	MinimalContractLength = time.Hour

	// DefaultContractValidity is the validity of a membership that
	// user.new_node_contract builds without a duration, and of the
	// membership that answers a join request, counted from its FiledAt.
	DefaultContractValidity = 365 * 24 * time.Hour
)

type Module interface {
	// Ready returns a channel that is closed once the module has applied the
	// initial active contract and is fully initialized.
	Ready() <-chan struct{}
	Identity() *astral.Identity
	// LocalSwarm returns the identities of swarm members reachable on this
	// device, excluding remote-only members.
	LocalSwarm() (list []*astral.Identity)
	// AdmitRelayContract is the rule for a relay-for contract a peer delivers:
	// its subject is this node or a local swarm member, both signatures
	// verify, and it has not expired. A non-nil sender, the node that
	// delivered it, must be a member too. It answers nil for any other kind.
	AdmitRelayContract(sender *astral.Identity, sc *auth.SignedContract) error
	// FetchRelayContracts asks every linked sibling at once for the relay
	// contracts issuer issued, and yields each answered contract that passes
	// AdmitRelayContract with the answering sibling as sender, with that
	// sibling. It ends when every sibling has answered, ctx ends, or the
	// consumer stops. It asks nothing outside the network zone.
	FetchRelayContracts(ctx *astral.Context, issuer *astral.Identity) iter.Seq2[*astral.Identity, *auth.SignedContract]
	// FetchRelayContractsReport is FetchRelayContracts with a completeness
	// report. complete, read after the sequence has ended, is true only when
	// every asked sibling answered without error before ctx ended and the
	// consumer did not stop early; no linked sibling is complete (a real
	// "no"). It is false when nothing was asked (outside the network zone).
	FetchRelayContractsReport(ctx *astral.Context, issuer *astral.Identity) (seq iter.Seq2[*astral.Identity, *auth.SignedContract], complete func() bool)
	// IsSwarmMember reports whether id is a current member of the local swarm.
	// It reports false on an unclaimed node and when the swarm cannot be read.
	IsSwarmMember(id *astral.Identity) bool
	// AtLeast reports whether the highest tier among the active memberships
	// the local user issued to id ranks at floor or above. It reports false on
	// an unclaimed node, for an expelled id, for a floor that is no tier, and
	// when the memberships cannot be read.
	AtLeast(id *astral.Identity, floor user.Tier) bool
	NewSyncNodesTask(remoteIdentity *astral.Identity) SyncNodesTask
	// PushToLocalSwarm broadcasts obj to every local swarm member except the
	// node itself using ctx; delivery is best-effort and failures are silently ignored.
	PushToLocalSwarm(ctx *astral.Context, obj astral.Object)
	// PushToSiblings sends obj to every linked sibling, each push on its own
	// and bounded; delivery is best-effort.
	PushToSiblings(ctx *astral.Context, obj astral.Object)
	// Expel permanently bans nodeID from the swarm. Only the active contract's
	// issuer may expel and the ban is irreversible.
	Expel(ctx *astral.Context, nodeID *astral.Identity) (*user.SignedExpulsion, error)
	// WasOwned reports whether a user contract has been active on this node,
	// including one that has since expired or been expelled.
	WasOwned() bool
	// SetPolicyDelegate stores d as the delegate of the named user policy
	// (swarm_join, swarm_invite or contract_accept), or clears it when d is
	// nil. Another name is an error.
	SetPolicyDelegate(ctx *astral.Context, name string, d *policy.Delegate) error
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
	// that answers req, once its effects, such as the contract in the auth
	// index, are applied. It blocks until Ready first. It passes progress
	// every other answer to req, an Approval, a Decline, a proposal or a
	// signature on one, in insertion order; a nil progress reports nothing. A
	// request whose Timeout passes with no result returns ErrRequestExpired.
	// A request the set does not hold returns an error.
	//
	// note: a Decline does not end the wait.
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
	// approves the request when approve is true and declines it otherwise. It
	// returns the entries that carry the answer, the answer first, and adds
	// none of them: user.answer_request adds them, and a SwarmReactor returns
	// them.
	//
	// A decline is a Decline signed by this node, for a request of any kind
	// and with no action check. An approval needs the answer action of the
	// request's kind for actor; without it AnswerAs returns ErrNoPower, and
	// for a kind with no approval ErrNotAnswerable. A kind whose answer this
	// node signs returns ErrNoPower too when the action is not this node's,
	// such as an app registration. An expired request returns
	// ErrRequestExpired. A repeated answer returns the entries of the first.
	//
	// why one function: user.answer_request and the reactors that answer on
	// their own write the same entries for the same request.
	AnswerAs(ctx *astral.Context, actor *astral.Identity, id *astral.ObjectID, approve bool) ([]astral.Object, error)
}
