package user

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// swarmKinds is the kind table of the module: the SwarmState kinds admission,
// request listings and Await read, and the answer kinds AnswerAs reads, by
// the object type of the signed request.
//
// note: LoadDependencies builds it before the store, and nothing writes it
// later, so readers take no lock.
type swarmKinds struct {
	swarm   swarmstate.Kinds
	answers map[string]usermod.AnswerKind
}

// kindClaims are the kinds the SwarmKindProviders among a list of modules
// declare.
type kindClaims struct {
	requests []usermod.SwarmKind
	results  []usermod.SwarmResultKind
	answers  map[string][]usermod.AnswerKind
	// types counts the request and result kinds that declare each type.
	types map[string]int
}

// loadedModules returns the modules the node loaded, or nil when node is not
// a core node.
func loadedModules(node astral.Node) []core.Module {
	cnode, ok := node.(*core.Node)
	if !ok {
		return nil
	}
	return cnode.Modules().Loaded()
}

// newSwarmKinds returns the kind table of the module's own kinds and of every
// SwarmKindProvider among modules. A provider's kind is dropped and logged
// when the module owns its type, another provider claims the type too, or the
// kind lacks a function. A provider's answer kind enters only for a request
// kind a provider added.
//
// why every claim of a shared type is dropped: modules come from a map in
// random order, and every node with the same modules builds the same table.
// why providers return only static descriptors: core runs the LoadDependencies
// of every module at once, so a provider's own LoadDependencies may still be
// setting the fields its functions read later.
func (mod *Module) newSwarmKinds(modules []core.Module) *swarmKinds {
	k := &swarmKinds{swarm: swarmstate.UserKinds(), answers: map[string]usermod.AnswerKind{}}
	for t, kind := range ownAnswerKinds {
		k.answers[t] = kind.bind(mod)
	}

	c := claimsOf(modules)
	for _, d := range c.requests {
		kind, complete := requestKindOf(d)
		if mod.claimable(k.swarm, d.Type, c.types[d.Type], complete) {
			k.swarm.Requests[d.Type] = kind
		}
	}
	for _, d := range c.results {
		kind, complete := resultKindOf(d)
		if mod.claimable(k.swarm, d.Type, c.types[d.Type], complete) {
			k.swarm.Results[d.Type] = kind
		}
	}
	for t, list := range c.answers {
		_, own := k.answers[t]
		_, request := k.swarm.Requests[t]
		switch {
		case own || !request || len(list) > 1:
			mod.log.Error("answer kind %v: the user module or another provider owns it, or the table holds no request of it; dropped", t)
		case list[0].Action == nil || list[0].Approve == nil:
			mod.log.Error("answer kind %v: lacks a function; dropped", t)
		default:
			k.answers[t] = list[0]
		}
	}
	return k
}

// claimsOf returns the kinds the SwarmKindProviders among modules declare.
func claimsOf(modules []core.Module) kindClaims {
	c := kindClaims{answers: map[string][]usermod.AnswerKind{}, types: map[string]int{}}
	for _, m := range modules {
		p, ok := m.(usermod.SwarmKindProvider)
		if !ok {
			continue
		}
		for _, d := range p.SwarmKinds() {
			c.requests = append(c.requests, d)
			c.types[d.Type]++
		}
		for _, d := range p.SwarmResultKinds() {
			c.results = append(c.results, d)
			c.types[d.Type]++
		}
		for t, a := range p.AnswerKinds() {
			c.answers[t] = append(c.answers[t], a)
		}
	}
	return c
}

// claimable reports whether a provider's kind of the type enters the table
// own: the table holds no kind of the type, one kind claims it, and the kind
// is complete. It logs every refusal.
func (mod *Module) claimable(own swarmstate.Kinds, objectType string, claims int, complete bool) bool {
	switch {
	case own.Known(objectType):
		mod.log.Error("swarm kind %v: the user module owns it; a provider's kind is dropped", objectType)
	case claims > 1:
		mod.log.Error("swarm kind %v: %v kinds claim it; all are dropped", objectType, claims)
	case !complete:
		mod.log.Error("swarm kind %v: lacks a type or a function; dropped", objectType)
	default:
		return true
	}
	return false
}

// requestKindOf returns the swarmstate form of a provider's request kind, and
// false when it lacks its type or a function, or its Result or Anchor is out of range.
func requestKindOf(d usermod.SwarmKind) (swarmstate.RequestKind, bool) {
	complete := d.Type != "" && d.Signing != nil && d.Valid != nil && d.Window != nil && d.Parties != nil &&
		d.Result >= usermod.ResultContract && d.Result <= usermod.ResultEntry &&
		d.Anchor >= usermod.AnchorMember && d.Anchor <= usermod.AnchorApp
	sign := d.Signing
	return swarmstate.RequestKind{
		Signing: func(obj astral.Object) swarmstate.Signing { return swarmstate.Signing(sign(obj)) },
		Valid:   d.Valid,
		Window:  d.Window,
		Parties: d.Parties,
		// note: ResultKind mirrors swarmstate.Result value for value;
		// TestSwarmKindValuesMatch checks it.
		Result: swarmstate.Result(d.Result),
		// note: AnchorKind mirrors swarmstate.Anchor the same way.
		Anchor: swarmstate.Anchor(d.Anchor),
	}, complete
}

// resultKindOf returns the swarmstate form of a provider's result kind, and
// false when it lacks its type or a function.
func resultKindOf(d usermod.SwarmResultKind) (swarmstate.ResultKind, bool) {
	complete := d.Type != "" && d.Signing != nil && d.Admit != nil && d.Ends != nil
	sign, admit := d.Signing, d.Admit
	return swarmstate.ResultKind{
		Signing: func(obj astral.Object) swarmstate.Signing { return swarmstate.Signing(sign(obj)) },
		// note: SwarmVerdict mirrors swarmstate.Verdict value for value;
		// TestSwarmKindValuesMatch checks it.
		Admit: func(set swarmstate.View, swarmUser *astral.Identity, obj astral.Object) swarmstate.Verdict {
			return swarmstate.Verdict(admit(set, swarmUser, obj))
		},
		Ends: d.Ends,
	}, complete
}
