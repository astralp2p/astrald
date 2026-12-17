package services

import (
	servicesapi "github.com/astralp2p/astral-go/api/services"
	servicesmod "github.com/astralp2p/astrald/mod/services"
	"github.com/astralp2p/astrald/mod/services/src/coordinator"
)

// RegisterNative makes the node identity the provider of names, answered by e.
func (mod *Module) RegisterNative(names []string, e servicesmod.Evaluator) (servicesmod.Registration, error) {
	for _, name := range names {
		if err := servicesapi.ValidateName(name); err != nil {
			return nil, err
		}
	}

	transport := &nativeTransport{eval: e, ready: make(chan struct{})}
	// why: a native service is open; the user's private list can hide it.
	binding, err := mod.coord.Register(mod.node.Identity(), names, true, transport)
	if err != nil {
		return nil, err
	}
	transport.binding = binding
	close(transport.ready)

	return &nativeRegistration{binding: binding}, nil
}

// nativeTransport answers each ask in-process from an Evaluator.
type nativeTransport struct {
	eval    servicesmod.Evaluator
	binding *coordinator.Binding
	// why: Register can queue asks for existing followers before it returns
	// the binding; ready holds them until binding is set.
	ready chan struct{}
}

func (t *nativeTransport) Send(ask *servicesapi.Ask) error {
	<-t.ready

	var u servicesapi.Update
	if v := t.eval.Evaluate(ask.CallerID, string(ask.Service)); v != nil {
		u = *v
	}
	u.Name = ask.Service
	u.ProviderID = nil

	return t.binding.Answer(&servicesapi.Answer{RequestID: ask.RequestID, Update: &u})
}

func (t *nativeTransport) Close() {}

// InProcess exempts the binding from probing and from retirement.
func (t *nativeTransport) InProcess() {}

type nativeRegistration struct {
	binding *coordinator.Binding
}

func (r *nativeRegistration) Changed() {
	_ = r.binding.Change(&servicesapi.Change{All: true})
}

func (r *nativeRegistration) Close() {
	r.binding.Close()
}
