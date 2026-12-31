package apphost

import (
	"errors"
	"fmt"
	"slices"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// ErrMixedClauses answers an apphost.request_contract that asks for actions of apps and actions of the node at once.
var ErrMixedClauses = errors.New("actions of apps and actions of the node need separate requests")

// ErrTooManyIssuedContracts answers an apphost.request_contract for a new contract while the app holds
// maxIssuedLinks of them.
var ErrTooManyIssuedContracts = errors.New("too many issued contracts")

// why these bounds: SwarmState is grow-only and no operation withdraws one contract. The numbers are provisional.
const (
	issuedLinkValidity = 7 * 24 * time.Hour
	issuedLinkRenewal  = 24 * time.Hour // the last part of the validity, in which a call issues a new contract
	maxIssuedLinks     = 16             // live contracts per app
)

// appOwned validates the clauses an app asks for, and reports whether they are for actions that apps own. Such an
// action has a type registered at runtime.
func appOwned(clauses []*authapi.Clause) (bool, error) {
	owned := isAppAction(clauses[0])
	for _, c := range clauses {
		if isAppAction(c) != owned {
			return false, ErrMixedClauses
		}
		// why !owned: a clause this node issues itself is not a request to an approver.
		if err := authapi.ValidateClause(c, !owned); err != nil {
			return false, err
		}
	}
	return owned, nil
}

func isAppAction(c *authapi.Clause) bool {
	_, runtime := astral.New(string(c.Type)).(*astral.RuntimeObject)
	return runtime
}

// issueLink returns a contract from this node to app that carries clauses, each for an action that an app owns. An
// external authority of each action must allow it.
//
// why ask on every call: the authority may have changed its mind since the live contract was issued.
// why ask before the lock: an authority may call an op of this module to find its answer.
func (mod *Module) issueLink(ctx *astral.Context, app *astral.Identity, clauses []*authapi.Clause) (*authapi.SignedContract, error) {
	for _, c := range clauses {
		if !mod.Auth.MayIssue(ctx, &authapi.IssueQuestion{Issuer: mod.node.Identity(), Subject: app, Clause: c}) {
			return nil, authapi.ErrNotPermitted
		}
	}

	mod.mu.Lock()
	defer mod.mu.Unlock()

	live, err := mod.issuedLinks(ctx, app)
	if err != nil {
		return nil, err
	}
	for _, link := range live {
		if time.Until(link.ExpiresAt.Time()) > issuedLinkRenewal &&
			holdsClauses(link.Clauses, clauses) && holdsClauses(clauses, link.Clauses) {
			return link, nil
		}
	}
	if len(live) >= maxIssuedLinks {
		return nil, ErrTooManyIssuedContracts
	}
	return mod.signLink(ctx, app, clauses)
}

// issuedLinks returns the live contracts issueLink made for app.
func (mod *Module) issuedLinks(ctx *astral.Context, app *astral.Identity) ([]*authapi.SignedContract, error) {
	links, err := mod.Auth.SignedContracts().WithIssuer(mod.node.Identity()).WithSubject(app).Find(ctx.ExcludeZone(astral.ZoneNetwork))
	if err != nil {
		return nil, fmt.Errorf("find the contracts of %v: %w", app, err)
	}
	return slices.DeleteFunc(links, func(link *authapi.SignedContract) bool {
		return !slices.ContainsFunc(link.Clauses, isAppAction)
	}), nil
}

// signLink signs a contract from this node to app as both parties and adds it to SwarmState, which indexes it.
func (mod *Module) signLink(ctx *astral.Context, app *astral.Identity, clauses []*authapi.Clause) (*authapi.SignedContract, error) {
	link := &authapi.SignedContract{Contract: &authapi.Contract{
		Issuer:    mod.node.Identity(),
		Subject:   app,
		Clauses:   clauses,
		ExpiresAt: astral.Time(time.Now().Add(issuedLinkValidity)),
	}}
	if err := mod.Auth.SignContract(ctx, link); err != nil {
		return nil, fmt.Errorf("sign the contract: %w", err)
	}
	if _, err := mod.User.SwarmAdd(ctx, link); err != nil {
		return nil, fmt.Errorf("add the contract to the swarm state: %w", err)
	}
	return link, nil
}
