package auth

import (
	"fmt"
	"slices"
	"strings"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

// ExternalAuthorizer answers one action type by asking an authority outside the
// node. How it asks is the auth.AuthorizeAsk it holds; what it does with the
// answer is the same either way.
//
// note: no answer is remembered between walks. One walk can put a question about
// the caller and one per issuer and set of constraints, bounded by maxIssuerQuestions.
type ExternalAuthorizer struct {
	log    *log.Logger
	config ExternalConfig
	action string
	ask    authapi.AuthorizeAsk
}

// NewExternalAuthorizer builds the authorizer for one action type over an ask.
// The ask is the astral-go interface, so an authority reached by means this
// module knows nothing about is registered the same way a configured one is.
func NewExternalAuthorizer(
	logger *log.Logger,
	action string,
	config ExternalConfig,
	ask authapi.AuthorizeAsk,
) *ExternalAuthorizer {
	return &ExternalAuthorizer{
		log:    logger,
		config: config.withDefaults(),
		action: action,
		ask:    ask,
	}
}

// newAuthorizeAsk selects the means from the endpoint's scheme.
func newAuthorizeAsk(mod *Module, config ExternalConfig) (authapi.AuthorizeAsk, error) {
	switch {
	case strings.HasPrefix(config.Endpoint, "http://"),
		strings.HasPrefix(config.Endpoint, "https://"):
		return newHTTPAuthorizer(config)

	case strings.HasPrefix(config.Endpoint, astralScheme):
		return newAstralAuthorizer(mod, config)

	default:
		return nil, fmt.Errorf(
			"endpoint %v names no transport: expected http://, https:// or %v",
			config.Endpoint, astralScheme,
		)
	}
}

// configAssignments turns the configured authorizers into one action-wide
// assignment per named action.
//
// note: several authorities for one action are an OR: one yes allows. The same
// endpoint twice for one action is refused, since the entries can disagree on
// the token and the timeout.
func configAssignments(configs []ExternalConfig) ([]*authapi.AuthorizerAssignment, error) {
	var list []*authapi.AuthorizerAssignment
	named := map[string]bool{}

	for _, config := range configs {
		if len(config.Actions) == 0 {
			return nil, fmt.Errorf("external authorizer %v: no actions named", config.Endpoint)
		}

		for _, action := range config.Actions {
			key := action + " " + config.Endpoint
			if named[key] {
				return nil, fmt.Errorf("external authorizer: %v names %v twice", action, config.Endpoint)
			}
			named[key] = true

			a := &authapi.AuthorizerAssignment{
				Action:     astral.String8(action),
				Endpoint:   astral.String8(config.Endpoint),
				Timeout:    astral.Duration(config.Timeout),
				TokenFile:  astral.String8(config.TokenFile),
				TokenEnv:   astral.String8(config.TokenEnv),
				TokenValue: astral.String8(config.TokenValue),
			}
			if err := a.Validate(); err != nil {
				return nil, fmt.Errorf("external authorizer: %w", err)
			}
			list = append(list, a)
		}
	}

	return list, nil
}

// assignmentConfig is the ExternalConfig an assignment describes.
func assignmentConfig(a *authapi.AuthorizerAssignment) ExternalConfig {
	return ExternalConfig{
		Endpoint:   string(a.Endpoint),
		TokenValue: string(a.TokenValue),
		TokenFile:  string(a.TokenFile),
		TokenEnv:   string(a.TokenEnv),
		Timeout:    time.Duration(a.Timeout),
	}
}

// addAssignment builds the authorizer an assignment names and adds it.
func (mod *Module) addAssignment(a *authapi.AuthorizerAssignment) error {
	config := assignmentConfig(a)

	ask, err := newAuthorizeAsk(mod, config)
	if err != nil {
		return fmt.Errorf("external authorizer: %w", err)
	}

	mod.AddExternalAuthorizer(string(a.Action), a.Actor, config, ask)

	return nil
}

// externalKey is the registry key of an assignment. A nil or zero actor makes
// it action-wide.
func externalKey(action string, actor *astral.Identity) string {
	if actor == nil || actor.IsZero() {
		return action
	}
	return action + "/" + actor.String()
}

// AddExternalAuthorizer binds an action type to one more authority, for one
// actor or, with a nil actor, for every actor. It replaces the authority bound
// to the same action, actor and endpoint.
//
// The ask is the astral-go interface, so an authority reached by means this
// module knows nothing about is added the same way an assigned one is.
func (mod *Module) AddExternalAuthorizer(action string, actor *astral.Identity, config ExternalConfig, ask authapi.AuthorizeAsk) {
	mod.externalMu.Lock()
	defer mod.externalMu.Unlock()

	key := externalKey(action, actor)
	old, _ := mod.external.Get(key)
	mod.external.Replace(key, append(withoutAuthorizer(old, config.Endpoint), NewExternalAuthorizer(mod.log, action, config, ask)))
}

// SetExternalAuthorizer binds an action type to one authority in place of every
// authority bound to the same action and actor.
func (mod *Module) SetExternalAuthorizer(action string, actor *astral.Identity, config ExternalConfig, ask authapi.AuthorizeAsk) {
	mod.externalMu.Lock()
	defer mod.externalMu.Unlock()

	mod.external.Replace(externalKey(action, actor), []*ExternalAuthorizer{NewExternalAuthorizer(mod.log, action, config, ask)})
}

// RemoveExternalAuthorizer unbinds the authority at endpoint from the action and
// actor, or every one of theirs when endpoint is empty.
func (mod *Module) RemoveExternalAuthorizer(action string, actor *astral.Identity, endpoint string) {
	mod.externalMu.Lock()
	defer mod.externalMu.Unlock()

	key := externalKey(action, actor)
	old, _ := mod.external.Get(key)
	next := withoutAuthorizer(old, endpoint)
	// why the delete: an actor whose last authority is gone reaches the action-wide ones again.
	if endpoint == "" || len(next) == 0 {
		mod.external.Delete(key)
		return
	}
	mod.external.Replace(key, next)
}

// withoutAuthorizer returns a new list without the authorizer at endpoint.
func withoutAuthorizer(list []*ExternalAuthorizer, endpoint string) []*ExternalAuthorizer {
	return slices.DeleteFunc(slices.Clone(list), func(h *ExternalAuthorizer) bool {
		return h.config.Endpoint == endpoint
	})
}

// externalAuthorizers returns the authorities to ask about actor: its own, or
// the action-wide ones when it has none.
func (mod *Module) externalAuthorizers(action string, actor *astral.Identity) []*ExternalAuthorizer {
	if list, ok := mod.external.Get(externalKey(action, actor)); ok {
		return list
	}
	list, _ := mod.external.Get(action)
	return list
}

// MayIssue asks the external authorities a walk would ask about the issuer.
//
// why not the walk: a yes about the issuer says that it may lend the action, and names no borrower.
func (mod *Module) MayIssue(ctx *astral.Context, q *authapi.IssueQuestion) bool {
	action := string(q.Clause.Type)
	return !isReservedType(action) && askAny(ctx, mod.externalAuthorizers(action, q.Issuer), q)
}

// askAny puts the question to every authority at once and reports whether one
// allows it. The first yes ends the wait and the questions still open.
//
// why a copy each: the walk sets another actor on the action as soon as this
// returns, while a question it no longer waits for may still be on its way out.
func askAny(ctx *astral.Context, authorizers []*ExternalAuthorizer, question astral.Object) bool {
	ctx, cancel := ctx.WithCancel()
	defer cancel()

	answers := make(chan bool, len(authorizers))
	for _, h := range authorizers {
		own, err := copyObject(question)
		if err != nil {
			h.log.Errorv(1, "external authorizer %v via %v: %v", h.action, h.ask, err)
			answers <- false
			continue
		}
		go func() { answers <- h.Authorize(ctx, own) }()
	}

	for range authorizers {
		if <-answers {
			return true
		}
	}
	return false
}

func copyObject(o astral.Object) (astral.Object, error) {
	raw, err := astral.EncodeBytes(o)
	if err != nil {
		return nil, err
	}
	return astral.DecodeAs[astral.Object](raw)
}

// Authorize puts the question to the authority.
//
// why a failure refuses: a question that could not be put is not an answer, and
// an authority that cannot be reached has permitted nothing.
func (h *ExternalAuthorizer) Authorize(ctx *astral.Context, question astral.Object) bool {
	bounded, cancel := ctx.WithTimeout(h.config.Timeout)
	defer cancel()

	allow, err := h.ask.Ask(bounded, question)
	if err != nil {
		// why: a question ended because another authority allowed it is not a fault of this one.
		if ctx.Err() == nil {
			h.log.Errorv(1, "external authorizer %v via %v: %v", h.action, h.ask, err)
		}
		return false
	}

	return allow
}
