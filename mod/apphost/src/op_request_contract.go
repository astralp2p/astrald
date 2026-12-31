package apphost

import (
	"errors"
	"fmt"
	"slices"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// ErrNoClauses answers an apphost.request_contract that asks for no clause.
var ErrNoClauses = errors.New("no permits asked")

// ErrNoUser answers an apphost.request_contract on a node no user claimed:
// it has no swarm to file the request in.
var ErrNoUser = errors.New("this node has no user")

// ErrMixedClauses answers an apphost.request_contract that asks for actions of
// apps and for actions of the node at once.
var ErrMixedClauses = errors.New("actions of apps and actions of the node need separate requests")

// ErrTooManyOpenRequests answers an apphost.request_contract that would file
// a contract request while the calling app, or this node, holds as many
// requests whose Timeout has not passed as it may.
var ErrTooManyOpenRequests = errors.New("too many open contract requests")

// The contract requests whose Timeout has not passed, answered or not, that
// this node holds at most: for one app, and for all its apps together.
//
// why caps: SwarmState is grow-only and every node of the swarm keeps every
// request; rate-limiting at the node that files is the v1 defence, and the
// numbers are provisional.
// why one cap per app as well: with a cap for this node alone, one app could
// block the requests of every other app it hosts for the request hour.
const (
	maxOpenContractRequestsPerApp = 4
	maxOpenContractRequests       = 16
)

type opRequestContractArgs struct {
	In  string
	Out string
}

// OpRequestContract answers an app this node hosts with a contract from this
// node to the app that carries the clauses it asks for. The app sends the
// clauses, each with its constraints, ended by eos; the op files them with
// Delegation zero.
//
// When a live chain link covers the clauses, the op answers it at once: a
// contract from this node to the app that holds each clause and names a
// request, whose parent link, a contract to this node from the user or a
// swarm member that names the same request, is active too. A link of a
// Privileged node needs no parent. Otherwise it files a ContractRequest,
// FiledBy this node with Identity the app, or re-attaches to the open
// request it filed for the app with the same clauses. It sends the entry ID
// of the request, each answer to it as it arrives, and its result: the one
// link from this node to the app that names the request.
//
// The link for actions that apps own has no parent link: this node issues it on
// an approval alone (linkApp).
//
// note: the live link is read from the auth index; the walk decides at use
// what it authorizes.
func (mod *Module) OpRequestContract(ctx *astral.Context, query *routing.IncomingQuery, args opRequestContractArgs) error {
	// why: read the web origin before accepting - EnRouteQueryExtras only
	// resolves while the query is en route, and Accept removes that entry.
	webOrigin, _ := mod.EnRouteQueryExtras(query.Nonce())[apphost.ExtraOriginWeb].(string)

	conn := query.AcceptRaw()
	ch := channel.New(conn, channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: an app asks its own host; a query off a link comes from a node
	// that relays for its caller, such as another host of the same app.
	if query.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(query.Origin()))
	}
	// why: any page the browser loads reaches the loopback WebSocket, and a
	// ContractRequest records no origin, so its approver cannot tell a page
	// from the app.
	if webOrigin != "" {
		return ch.Send(astral.NewErrOriginNotAllowed(webOrigin))
	}
	app := query.Caller()
	// why: a local caller carrying no identity is promoted to this node (core/router.go).
	if app.IsEqual(mod.node.Identity()) {
		return ch.Send(authapi.ErrNotPermitted)
	}
	if !mod.Auth.Authorize(ctx, &apphostapi.HostedIdentityRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(app)}}) {
		return ch.Send(authapi.ErrNotPermitted)
	}
	if mod.User == nil || mod.User.Identity() == nil {
		return ch.Send(astral.Err(ErrNoUser))
	}
	var asked []*authapi.Clause
	if err := ch.Switch(channel.Collect(&asked), channel.BreakOnEOS, channel.FailOnEOF()); err != nil {
		return ch.Send(astral.Err(err))
	}
	asked = undelegable(asked)
	if len(asked) == 0 {
		return ch.Send(astral.Err(ErrNoClauses))
	}
	if err := checkAsked(asked); err != nil {
		return ch.Send(astral.Err(err))
	}

	self := mod.node.Identity()
	local := ctx.ExcludeZone(astral.ZoneNetwork)
	links, err := mod.Auth.SignedContracts().WithIssuer(self).WithSubject(app).Find(local)
	if err != nil {
		mod.log.Errorv(1, "error finding the contracts of %v: %v", app, err)
	}
	alone := authmod.AreAppActions(asked) || mod.Auth.Authorize(ctx, &user.SwarmManagerRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(self)}})
	var parents []*authapi.SignedContract
	if !alone && len(links) > 0 {
		if parents, err = mod.Auth.SignedContracts().WithSubject(self).Find(local); err != nil {
			mod.log.Errorv(1, "error finding the contracts of %v: %v", self, err)
		}
	}
	for _, link := range links {
		if link.RequestID == nil || !holdsClauses(link.Clauses, asked) {
			continue
		}
		// why the parent's issuer: an app whose approver was expelled or lapsed files a fresh request.
		if alone || slices.ContainsFunc(parents, func(p *authapi.SignedContract) bool {
			return p.RequestID != nil && p.RequestID.IsEqual(link.RequestID) && !p.Issuer.IsEqual(self) &&
				(p.Issuer.IsEqual(mod.User.Identity()) || mod.User.IsSwarmMember(p.Issuer))
		}) {
			return ch.Send(link)
		}
	}

	// why after the clauses: the watch reads the conn, so it starts once the
	// app has sent everything it sends.
	waitCtx, stop := routing.UntilDisconnect(ctx, conn)
	defer stop()

	id, err := mod.contractRequest(waitCtx, app, asked)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if err = ch.Send(id); err != nil {
		return err
	}
	res, err := mod.User.SwarmAwait(waitCtx, id, func(answer astral.Object) { _ = ch.Send(answer) })
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(res)
}

// checkAsked refuses a clause no request may ask for, and a request for actions of apps and of the node at once.
//
// why no mix: a different contract answers each, and one request has one result.
func checkAsked(clauses []*authapi.Clause) error {
	owned := authmod.IsAppAction(clauses[0])
	for _, c := range clauses {
		if authmod.IsAppAction(c) != owned {
			return ErrMixedClauses
		}
		if err := authapi.ValidateClause(c, !owned); err != nil {
			return err
		}
	}
	return nil
}

// undelegable returns a copy of each clause with Delegation zero.
//
// why: an app asks for authority it holds and does not pass on, so its link
// carries each clause without the hop count the request wrote.
func undelegable(clauses []*authapi.Clause) []*authapi.Clause {
	out := make([]*authapi.Clause, 0, len(clauses))
	for _, clause := range clauses {
		if clause == nil {
			continue
		}
		p := *clause
		p.Delegation = 0
		out = append(out, &p)
	}
	return out
}

// contractRequestTally is what contractRequest reads of the contract requests
// this node filed whose Timeout has not passed.
type contractRequestTally struct {
	// match is the entry ID of such a request for the app with the same
	// clauses and no result yet, or nil.
	match  *astral.ObjectID
	forApp int
	total  int
}

// contractRequest returns the entry ID of the open contract request this node
// filed for app with the clauses asked, or files one within the caps.
//
// why mu: two calls with the same clauses would each find no request and
// file one.
// why no cache of requests: the set holds them, and it survives a restart.
func (mod *Module) contractRequest(ctx *astral.Context, app *astral.Identity, asked []*authapi.Clause) (*astral.ObjectID, error) {
	mod.mu.Lock()
	defer mod.mu.Unlock()

	open, err := mod.openContractRequests(ctx, app, asked)
	switch {
	case err != nil:
		return nil, err
	case open.match != nil:
		return open.match, nil
	case open.forApp >= maxOpenContractRequestsPerApp, open.total >= maxOpenContractRequests:
		return nil, ErrTooManyOpenRequests
	}
	return mod.fileContractRequest(ctx, app, asked)
}

// openContractRequests counts the contract requests this node filed whose
// Timeout has not passed, those for app among them, and finds the one for app
// with the clauses asked that has no result.
//
// why a request with a result counts: the caps bound how many requests this
// node adds to the grow-only set per request hour, and an answerer may answer
// at once.
// why no re-attach to a request with a result: the op answers the live link
// while the chain is live, and a chain whose approver left needs a fresh
// request.
func (mod *Module) openContractRequests(ctx *astral.Context, app *astral.Identity, asked []*authapi.Clause) (open contractRequestTally, err error) {
	self, now := mod.node.Identity(), time.Now()
	var matches []*astral.ObjectID
	answered := map[astral.ObjectID]bool{}
	err = mod.User.SwarmEach(ctx, func(id *astral.ObjectID, obj astral.Object) bool {
		switch e := obj.(type) {
		case *authapi.SignedContract:
			if !e.IsNil() && e.RequestID != nil && e.Subject.IsEqual(app) {
				answered[*e.RequestID] = true
			}
		case *user.SignedContractRequest:
			if e.IsNil() || !e.FiledBy.IsEqual(self) || e.Expired(now) {
				return true
			}
			open.total++
			if e.Identity.IsEqual(app) {
				open.forApp++
				if holdsClauses(e.Permits, asked) && holdsClauses(asked, e.Permits) {
					matches = append(matches, id)
				}
			}
		}
		return true
	})
	for _, id := range matches {
		if !answered[*id] {
			open.match = id
			break
		}
	}
	return open, err
}

// fileContractRequest signs, as this node, a ContractRequest of clauses for
// app, adds it to SwarmState, and returns its entry ID.
func (mod *Module) fileContractRequest(ctx *astral.Context, app *astral.Identity, clauses []*authapi.Clause) (*astral.ObjectID, error) {
	self := mod.node.Identity()
	body := user.NewContractRequest(self, app, clauses)
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(self), body)
	if err != nil {
		return nil, fmt.Errorf("sign the contract request: %w", err)
	}
	id, err := mod.User.SwarmAdd(ctx, &user.SignedContractRequest{ContractRequest: body, FiledBySig: sig})
	if err != nil {
		return nil, fmt.Errorf("file the contract request: %w", err)
	}
	return id, nil
}

// holdsClauses reports whether have holds a clause equal to each clause of
// want: the same action, constraints and delegation.
func holdsClauses(have, want []*authapi.Clause) bool {
	held := map[astral.ObjectID]bool{}
	for _, p := range have {
		if p == nil {
			continue
		}
		if id, err := astral.ResolveObjectID(p); err == nil {
			held[*id] = true
		}
	}
	for _, p := range want {
		if p == nil {
			return false
		}
		id, err := astral.ResolveObjectID(p)
		if err != nil || !held[*id] {
			return false
		}
	}
	return true
}
