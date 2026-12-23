package user_test

import (
	"testing"

	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
)

// note: both filters run on an unclaimed node, so the swarm is empty and the node has no user.

// depsFiltersIdentities returns the identities a dir filter sees: the zero ones and a fresh one.
func depsFiltersIdentities() map[string]*astral.Identity {
	return map[string]*astral.Identity{
		"nil":       nil,
		"anyone":    astral.Anyone,
		"generated": secp256k1.Identity(secp256k1.PublicKey(secp256k1.New())),
	}
}

func TestLocalSwarmFilterOnUnclaimedNode(t *testing.T) {
	mod := runListenPortsNode(t, listenPortsModules, nil)

	filter := mod.Dir.GetFilter("localswarm")
	if filter == nil {
		t.Fatal("dir has no localswarm filter")
	}

	for name, id := range depsFiltersIdentities() {
		if filter(id) {
			t.Errorf("localswarm(%v) = true on an unclaimed node; want false", name)
		}
	}
}

func TestLocalUserFilterOnUnclaimedNode(t *testing.T) {
	mod := runListenPortsNode(t, listenPortsModules, nil)

	filter := mod.Dir.GetFilter("localuser")
	if filter == nil {
		t.Fatal("dir has no localuser filter")
	}

	for name, id := range depsFiltersIdentities() {
		if filter(id) {
			t.Errorf("localuser(%v) = true on an unclaimed node; want false", name)
		}
	}
}
