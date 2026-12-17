package auth

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// ErrNotRequestable refuses a permit for an action that no request may ask
// for (RequestablePermit).
var ErrNotRequestable = errors.New("action not requestable")

// PermitValidity is the validity of a contract that answers a request for
// permits, before the issuer's own expiry bounds it (PermitExpiry).
//
// why 10 years: no link is renewed yet and expelling is the only stop, so a
// link lasts as long as an app registration (chain decision 3, proposed).
const PermitValidity = 10 * 365 * 24 * time.Hour

// notRequestable lists the actions RequestablePermit refuses.
//
// why sudo: the permit acts and signs as its issuer.
// why hosted_app: it makes its issuer the host of its subject.
// why the Membership and management permits: they make an identity a swarm
// member or give it a power.
// why swarm administration, join and expel: only the user adds and removes
// nodes.
// why shell, node configuration, app and VFS management: they administer the
// node that signs the permit.
// why object storage and administration, app hosting and connect: only the
// user and the node itself hold them at a chain link, so the node that answers
// a request passes them through its own node clause alone, and its link would
// give the filer's app that node's own rights (authorizers matrix).
// note: the connect entry stops only a request that names ConnectAction. A
// Privileged chain that carries AdminNetwork carries ConnectAction as well
// (AuthorizeConnectAsNetworkAdmin in mod/user), so the ops that check
// ConnectAction, the kcp listener and port ops included, are open to such a
// chain.
// why the registration and contract request answers: a link carrying one would
// let its subject approve requests, its own host's registration included.
// why the answer_request call: the node, the user and the manager hold it by
// role, never by contract.
// why the swarm roles and the swarm actions: a membership grants a role, and
// a role backs the actions; no request carries either.
var notRequestable = []string{
	auth.SudoAction{}.ObjectType(),
	apphost.HostedAppAction{}.ObjectType(),
	user.MemberAction{}.ObjectType(),
	user.ManageSwarmAction{}.ObjectType(),
	user.ManageUserDataAction{}.ObjectType(),
	user.AdminSwarmAction{}.ObjectType(),
	user.ApproveJoinAction{}.ObjectType(),
	user.ApproveExpelAction{}.ObjectType(),
	shell.ShellAction{}.ObjectType(),
	auth.ConfigureNodeStateAction{}.ObjectType(),
	auth.AdminManageAppsAction{}.ObjectType(),
	vfs.ManageAction{}.ObjectType(),
	auth.StoreObjectsAction{}.ObjectType(),
	auth.AdminObjectsAction{}.ObjectType(),
	auth.ServeAppsAction{}.ObjectType(),
	nodes.ConnectAction{}.ObjectType(),
	apphost.ApproveAppRegistrationAction{}.ObjectType(),
	user.ApproveContractRequestAction{}.ObjectType(),
	user.AnswerRequestAction{}.ObjectType(),
	user.SwarmManagerRole{}.ObjectType(),
	user.SwarmTrustedMemberRole{}.ObjectType(),
	user.SwarmMemberRole{}.ObjectType(),
	user.ClaimNodeAction{}.ObjectType(),
	user.AdoptNodeAction{}.ObjectType(),
	user.ExpelNodeAction{}.ObjectType(),
	user.IntroduceNodeAction{}.ObjectType(),
	user.FileExpelRequestAction{}.ObjectType(),
	user.ManageMnemonicAction{}.ObjectType(),
}

// RequestablePermit returns the first reason no request may ask for p, or
// nil. A permit that auth.ValidateClause refuses, and a permit with
// constraints for an action that is not auth.Constrainable, wrap
// auth.ErrInvalidClause. A permit for an action of the deny-list wraps
// ErrNotRequestable.
//
// why the constraint rule: the walk ignores the constraints of an action that
// does not evaluate them, so such a permit would be honoured in full, wider
// than the request shows.
func RequestablePermit(p *auth.Clause) error {
	if err := auth.ValidateClause(p); err != nil {
		return err
	}
	action := string(p.Type)
	_, constrainable := astral.New(action).(auth.Constrainable)
	if !constrainable && p.Constraints != nil && len(p.Constraints.Objects()) > 0 {
		return fmt.Errorf("%w: %v: constraints the action ignores", auth.ErrInvalidClause, action)
	}
	if slices.Contains(notRequestable, action) {
		return fmt.Errorf("%w: %v", ErrNotRequestable, action)
	}
	return nil
}

// PermitExpiry returns the expiry of a contract that answers req: req.FiledAt
// plus validity, but no later than issuerExpiry, the expiry of the link the
// issuer holds its authority by. A zero issuerExpiry sets no bound.
//
// Both links of a request take their expiry from it. The Privileged node →
// host link passes the expiry of the Privileged node's membership, and the
// host → app link passes the expiry of the Privileged node → host link, so a
// link never outlives its parent (chain decision 9, proposed). The result is
// a function of its arguments alone, so every node that builds or checks a
// link of req builds the same body.
func PermitExpiry(req *user.ContractRequest, validity time.Duration, issuerExpiry astral.Time) astral.Time {
	if req == nil {
		return astral.Time{}
	}
	expires := req.FiledAt.Time().Add(validity)
	if bound := issuerExpiry.Time(); !bound.IsZero() && bound.Before(expires) {
		expires = bound
	}
	return astral.Time(expires)
}
