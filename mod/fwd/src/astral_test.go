package fwd

import (
	"context"
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/astral"
)

// note: astralTestModule returns a module whose node is nodeID and whose Dir resolves only "alice".
func astralTestModule(nodeID, alice *astral.Identity) *Module {
	return &Module{
		Deps: Deps{Dir: stubDir{names: map[string]*astral.Identity{"alice": alice}}},
		node: stubNode{id: nodeID},
	}
}

func TestNewAstralServerPlainServiceUsesNodeIdentity(t *testing.T) {
	nodeID := astral.GenerateIdentity()
	mod := astralTestModule(nodeID, astral.GenerateIdentity())
	router := newRecordingRouter(nil, errors.New("unused"))

	srv, err := NewAstralServer(mod, "svc", router)
	if err != nil {
		t.Fatalf("NewAstralServer: %v", err)
	}
	if !srv.identity.IsEqual(nodeID) {
		t.Errorf("identity = %v, want node identity %v", srv.identity, nodeID)
	}
	if srv.serviceName != "svc" {
		t.Errorf("serviceName = %q, want %q", srv.serviceName, "svc")
	}
	if srv.Module != mod {
		t.Error("Module is not the constructor's module")
	}
}

func TestNewAstralServerIdentityPrefixResolvesThroughDir(t *testing.T) {
	alice := astral.GenerateIdentity()
	mod := astralTestModule(astral.GenerateIdentity(), alice)

	srv, err := NewAstralServer(mod, "alice@svc", newRecordingRouter(nil, errors.New("unused")))
	if err != nil {
		t.Fatalf("NewAstralServer: %v", err)
	}
	if !srv.identity.IsEqual(alice) {
		t.Errorf("identity = %v, want alice %v", srv.identity, alice)
	}
	if srv.serviceName != "svc" {
		t.Errorf("serviceName = %q, want %q", srv.serviceName, "svc")
	}
}

func TestNewAstralServerUnknownIdentityFails(t *testing.T) {
	mod := astralTestModule(astral.GenerateIdentity(), astral.GenerateIdentity())

	srv, err := NewAstralServer(mod, "ghost@svc", newRecordingRouter(nil, errors.New("unused")))
	if err == nil {
		t.Fatal("NewAstralServer(ghost@svc) returned nil error")
	}
	if srv != nil {
		t.Errorf("server = %v, want nil", srv)
	}
}

func TestAstralServerRunReturnsObsolete(t *testing.T) {
	mod := astralTestModule(astral.GenerateIdentity(), astral.GenerateIdentity())
	srv, err := NewAstralServer(mod, "svc", newRecordingRouter(nil, errors.New("unused")))
	if err != nil {
		t.Fatalf("NewAstralServer: %v", err)
	}

	err = srv.Run(astral.NewContext(context.Background()))
	if err == nil || err.Error() != "obsolete" {
		t.Fatalf("Run = %v, want error %q", err, "obsolete")
	}
}

func TestAstralServerRouteQueryReturnsTargetError(t *testing.T) {
	errTarget := errors.New("target failed")
	router := newRecordingRouter(newRecordingWriteCloser(), errTarget)
	mod := astralTestModule(astral.GenerateIdentity(), astral.GenerateIdentity())
	srv, err := NewAstralServer(mod, "svc", router)
	if err != nil {
		t.Fatalf("NewAstralServer: %v", err)
	}

	q := astral.Launch(astral.NewQuery(nil, nil, "svc"))
	dst, err := srv.RouteQuery(astral.NewContext(context.Background()), q, newRecordingWriteCloser())
	if !errors.Is(err, errTarget) {
		t.Errorf("err = %v, want %v", err, errTarget)
	}
	if dst != nil {
		t.Errorf("writer = %v, want nil", dst)
	}
}

func TestAstralServerRouteQueryPassesThroughToTarget(t *testing.T) {
	result := newRecordingWriteCloser()
	router := newRecordingRouter(result, nil)
	mod := astralTestModule(astral.GenerateIdentity(), astral.GenerateIdentity())
	srv, err := NewAstralServer(mod, "svc", router)
	if err != nil {
		t.Fatalf("NewAstralServer: %v", err)
	}

	q := astral.Launch(astral.NewQuery(nil, nil, "svc"))
	w := newRecordingWriteCloser()
	dst, err := srv.RouteQuery(astral.NewContext(context.Background()), q, w)
	if err != nil {
		t.Fatalf("RouteQuery: %v", err)
	}
	if dst != result {
		t.Errorf("writer = %v, want the target's writer", dst)
	}

	calls := router.recorded()
	if len(calls) != 1 {
		t.Fatalf("target calls = %d, want 1", len(calls))
	}
	if calls[0].query != q {
		t.Error("target received a different query")
	}
	if calls[0].w != w {
		t.Error("target received a different writer")
	}
}

func TestAstralServerStringAndTarget(t *testing.T) {
	router := newRecordingRouter(nil, errors.New("unused"))
	mod := astralTestModule(astral.GenerateIdentity(), astral.GenerateIdentity())
	srv, err := NewAstralServer(mod, "svc", router)
	if err != nil {
		t.Fatalf("NewAstralServer: %v", err)
	}

	if got := srv.String(); got != "astral://svc" {
		t.Errorf("String = %q, want %q", got, "astral://svc")
	}
	if srv.Target() != router {
		t.Error("Target is not the constructor's router")
	}
}

func TestAstralTargetRouteQueryUsesFreshNoncePerCall(t *testing.T) {
	caller := astral.GenerateIdentity()
	target := astral.GenerateIdentity()
	template := astral.NewQuery(caller, target, "svc?x=1")
	templateNonce := template.Nonce
	router := newRecordingRouter(newRecordingWriteCloser(), nil)

	at, err := NewAstralTarget(template, router, "label")
	if err != nil {
		t.Fatalf("NewAstralTarget: %v", err)
	}

	ctx := astral.NewContext(context.Background())
	incoming := astral.Launch(astral.NewQuery(nil, nil, "incoming"))
	for i := 0; i < 2; i++ {
		if _, err := at.RouteQuery(ctx, incoming, newRecordingWriteCloser()); err != nil {
			t.Fatalf("RouteQuery %d: %v", i, err)
		}
	}

	calls := router.recorded()
	if len(calls) != 2 {
		t.Fatalf("router calls = %d, want 2", len(calls))
	}
	for i, c := range calls {
		if c.query == incoming {
			t.Errorf("call %d: router received the incoming query, want a template clone", i)
		}
		q := c.query.Query
		if !q.Caller.IsEqual(caller) || !q.Target.IsEqual(target) {
			t.Errorf("call %d: caller/target = %v/%v, want %v/%v", i, q.Caller, q.Target, caller, target)
		}
		if q.QueryString != template.QueryString {
			t.Errorf("call %d: query = %q, want %q", i, q.QueryString, template.QueryString)
		}
		if q.Nonce == templateNonce {
			t.Errorf("call %d: nonce reuses the template nonce %v", i, templateNonce)
		}
	}
	if calls[0].query.Nonce == calls[1].query.Nonce {
		t.Errorf("both calls use nonce %v", calls[0].query.Nonce)
	}
	if template.Nonce != templateNonce {
		t.Errorf("template nonce = %v, want unchanged %v", template.Nonce, templateNonce)
	}
}

func TestAstralTargetRouteQueryReturnsRouterError(t *testing.T) {
	errRoute := errors.New("route failed")
	router := newRecordingRouter(nil, errRoute)
	at, err := NewAstralTarget(astral.NewQuery(nil, nil, "svc"), router, "label")
	if err != nil {
		t.Fatalf("NewAstralTarget: %v", err)
	}

	w := newRecordingWriteCloser()
	dst, err := at.RouteQuery(astral.NewContext(context.Background()), nil, w)
	if !errors.Is(err, errRoute) {
		t.Errorf("err = %v, want %v", err, errRoute)
	}
	if dst != nil {
		t.Errorf("writer = %v, want nil", dst)
	}

	calls := router.recorded()
	if len(calls) != 1 {
		t.Fatalf("router calls = %d, want 1", len(calls))
	}
	if calls[0].w != w {
		t.Error("router received a different writer")
	}
}

func TestAstralTargetString(t *testing.T) {
	at, err := NewAstralTarget(astral.NewQuery(nil, nil, "svc"), newRecordingRouter(nil, errors.New("unused")), "a@b:svc")
	if err != nil {
		t.Fatalf("NewAstralTarget: %v", err)
	}

	if got := at.String(); got != "astral://a@b:svc" {
		t.Errorf("String = %q, want %q", got, "astral://a@b:svc")
	}
}
