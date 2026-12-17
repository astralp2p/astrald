package apphost

import (
	"errors"
	"fmt"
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

// ErrNoPermits answers an apphost.request_contract that asks for no permit.
var ErrNoPermits = errors.New("no permits asked")

// ErrNoUser answers an apphost.request_contract on a node no user claimed:
// it has no swarm to file the request in.
var ErrNoUser = errors.New("this node has no user")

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
// node to the app that carries the permits it asks for. The app sends the
// permits, each with its constraints, ended by eos; the op files them with
// Delegation zero.
//
// When a live chain link covers the permits, the op answers it at once: a
// contract from this node to the app that holds each permit and names a
// request, whose parent link, a contract to this node from the user or a
// swarm member that names the same request, is active too. A link of a
// Privileged node needs no parent. Otherwise it files a ContractRequest,
// FiledBy this node with Identity the app, or re-attaches to the open
// request it filed for the app with the same permits. It sends the entry ID
// of the request, each answer to it as it arrives, and its result: the one
// link from this node to the app that names the request.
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
	asked, err := receivePermits(ch)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if link := mod.liveChain(ctx, app, asked); link != nil {
		return ch.Send(link)
	}

	// why after the permits: the watch reads the conn, so it starts once the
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

// receivePermits reads the permits of an apphost.request_contract until eos
// and returns them with Delegation zero. It refuses an empty list and a
// permit authmod.RequestablePermit refuses.
//
// why Delegation zero: the app's link is the last of its chain and carries
// each permit undelegable; the parent link carries it one higher.
func receivePermits(ch *channel.Channel) ([]*authapi.Clause, error) {
	var asked []*authapi.Clause
	if err := ch.Switch(channel.Collect(&asked), channel.BreakOnEOS, channel.FailOnEOF()); err != nil {
		return nil, err
	}
	asked = undelegable(asked)
	if len(asked) == 0 {
		return nil, ErrNoPermits
	}
	for _, p := range asked {
		if err := authmod.RequestablePermit(p); err != nil {
			return nil, err
		}
	}
	return asked, nil
}

// undelegable returns a copy of each permit with Delegation zero.
//
// why: an app asks for authority it holds and does not pass on, so its link
// carries each permit without the hop count the request wrote.
func undelegable(permits []*authapi.Clause) []*authapi.Clause {
	out := make([]*authapi.Clause, 0, len(permits))
	for _, permit := range permits {
		if permit == nil {
			continue
		}
		p := *permit
		p.Delegation = 0
		out = append(out, &p)
	}
	return out
}

// liveChain returns an active contract from this node to app that names a
// request and holds each permit of asked, while this node is a manager or
// the link has a live parent link, or nil.
//
// why a manager needs no parent: it heads the chain of a link it issues.
func (mod *Module) liveChain(ctx *astral.Context, app *astral.Identity, asked []*authapi.Clause) *authapi.SignedContract {
	self := mod.node.Identity()
	links, err := mod.Auth.SignedContracts().
		WithIssuer(self).
		WithSubject(app).
		Find(ctx.ExcludeZone(astral.ZoneNetwork))
	if err != nil {
		mod.log.Errorv(1, "error finding the contracts of %v: %v", app, err)
		return nil
	}
	manager := mod.Auth.Authorize(ctx, &user.SwarmManagerRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(self)}})
	for _, link := range links {
		if link.RequestID != nil && holdsPermits(link.Clauses, asked) && (manager || mod.hasLiveParent(ctx, link.RequestID)) {
			return link
		}
	}
	return nil
}

// hasLiveParent reports whether an active contract to this node from another
// identity names the request id, and its issuer is the user or a swarm
// member.
//
// why the issuer: an app whose approver was expelled or lapsed files a fresh
// request, which is the one path to re-issue its chain.
func (mod *Module) hasLiveParent(ctx *astral.Context, id *astral.ObjectID) bool {
	self := mod.node.Identity()
	parents, err := mod.Auth.SignedContracts().
		WithSubject(self).
		Find(ctx.ExcludeZone(astral.ZoneNetwork))
	if err != nil {
		mod.log.Errorv(1, "error finding the contracts of %v: %v", self, err)
		return false
	}
	for _, p := range parents {
		if p.RequestID == nil || !p.RequestID.IsEqual(id) || p.Issuer.IsEqual(self) {
			continue
		}
		if p.Issuer.IsEqual(mod.User.Identity()) || mod.User.IsSwarmMember(p.Issuer) {
			return true
		}
	}
	return false
}

// contractRequestTally is what contractRequest reads of the contract requests
// this node filed whose Timeout has not passed.
type contractRequestTally struct {
	// match is the entry ID of such a request for the app with the same
	// permits and no result yet, or nil.
	match  *astral.ObjectID
	forApp int
	total  int
}

// contractRequest returns the entry ID of the open contract request this node
// filed for app with the permits asked, or files one within the caps.
//
// why mu: two calls with the same permits would each find no request and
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
// with the permits asked that has no result.
//
// why a request with a result counts: the caps bound how many requests this
// node adds to the grow-only set per request hour, and an answerer may answer
// at once.
// why no re-attach to a request with a result: liveChain answers its link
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
				if holdsPermits(e.Permits, asked) && holdsPermits(asked, e.Permits) {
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

// fileContractRequest signs, as this node, a ContractRequest of permits for
// app, adds it to SwarmState, and returns its entry ID.
func (mod *Module) fileContractRequest(ctx *astral.Context, app *astral.Identity, permits []*authapi.Clause) (*astral.ObjectID, error) {
	self := mod.node.Identity()
	body := user.NewContractRequest(self, app, permits)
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

// holdsPermits reports whether have holds a permit equal to each permit of
// want: the same action, constraints and delegation.
func holdsPermits(have, want []*authapi.Clause) bool {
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
