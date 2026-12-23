package gateway

import (
	"errors"
	"net"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	gatewaymod "github.com/astralp2p/astrald/mod/gateway"
)

// regNodeIdleConn returns an idle gateway-side conn and the peer end of its pipe.
func regNodeIdleConn(t *testing.T, identity *astral.Identity) (*idleConn, net.Conn) {
	t.Helper()
	local, peer := net.Pipe()
	t.Cleanup(func() { local.Close(); peer.Close() })
	return newIdleConn(pipeConn{Conn: local}, roleGateway, identity, log.New(identity)), peer
}

func regNodeIsDone(c *idleConn) bool {
	select {
	case <-c.Done():
		return true
	default:
		return false
	}
}

// Close closes every idle conn of the node.
func TestRegisteredNodeCloseClosesIdleConns(t *testing.T) {
	id := astral.GenerateIdentity()
	node := &registeredNode{Identity: id, Nonce: astral.NewNonce()}
	first, _ := regNodeIdleConn(t, id)
	second, _ := regNodeIdleConn(t, id)
	node.idleConns.Add(first)
	node.idleConns.Add(second)

	if err := node.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !regNodeIsDone(first) || !regNodeIsDone(second) {
		t.Errorf("idle conns done: first %v, second %v; want both", regNodeIsDone(first), regNodeIsDone(second))
	}
}

// Unregistering an identity that holds no registration reports it.
func TestUnregisterRefusesUnregisteredNode(t *testing.T) {
	mod := &Module{log: log.New(astral.GenerateIdentity())}
	other := astral.GenerateIdentity()
	mod.registeredNodes.Set(other.String(), &registeredNode{Identity: other})

	err := mod.unregister(astral.GenerateIdentity())
	if !errors.Is(err, gatewaymod.ErrNodeNotRegistered) {
		t.Fatalf("got %v, want %v", err, gatewaymod.ErrNodeNotRegistered)
	}
	if _, ok := mod.registeredNodeByIdentity(other); !ok {
		t.Error("another node's registration was removed")
	}
}

// Unregistering removes the node, closes its idle conns, and removes and
// closes only the connectors that target it.
func TestUnregisterClosesIdleConnsAndTargetConnectors(t *testing.T) {
	mod := &Module{log: log.New(astral.GenerateIdentity())}
	target, bystander, caller := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()

	idle, _ := regNodeIdleConn(t, target)
	node := &registeredNode{Identity: target, Nonce: astral.NewNonce()}
	node.idleConns.Add(idle)
	mod.registeredNodes.Set(target.String(), node)
	otherNode := &registeredNode{Identity: bystander, Nonce: astral.NewNonce()}
	mod.registeredNodes.Set(bystander.String(), otherNode)

	reservedForTarget, _ := regNodeIdleConn(t, target)
	reservedForBystander, _ := regNodeIdleConn(t, bystander)
	targeting := &connector{Identity: caller, Nonce: astral.NewNonce(), Target: target, reserved: reservedForTarget}
	unreserved := &connector{Identity: caller, Nonce: astral.NewNonce(), Target: target}
	bystanding := &connector{Identity: caller, Nonce: astral.NewNonce(), Target: bystander, reserved: reservedForBystander}
	mod.connectors.Add(targeting)
	mod.connectors.Add(unreserved)
	mod.connectors.Add(bystanding)

	if err := mod.unregister(target); err != nil {
		t.Fatalf("unregister: %v", err)
	}

	if _, ok := mod.registeredNodeByIdentity(target); ok {
		t.Error("the target is still registered")
	}
	if got, ok := mod.registeredNodeByIdentity(bystander); !ok || got != otherNode {
		t.Error("another node's registration was removed")
	}
	if !regNodeIsDone(idle) {
		t.Error("the target's idle conn is still open")
	}
	if !regNodeIsDone(reservedForTarget) {
		t.Error("the conn reserved by a target connector is still open")
	}
	if remaining := mod.connectors.Clone(); len(remaining) != 1 || remaining[0] != bystanding {
		t.Errorf("connectors left: got %v, want only the bystander's", remaining)
	}
	if regNodeIsDone(reservedForBystander) {
		t.Error("the conn reserved by another node's connector was closed")
	}
}
