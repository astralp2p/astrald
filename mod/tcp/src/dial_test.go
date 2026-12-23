package tcp

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/kcp"
	apitcp "github.com/astralp2p/astral-go/api/tcp"
	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
)

// dialModule returns a Module whose dial setting is unbound, with the given
// dial flag stored when non-nil.
func dialModule(t *testing.T, dial *astral.Bool) *Module {
	t.Helper()

	mod := &Module{
		config: Config{
			DialTimeout:     5 * time.Second,
			LinkIdlePing:    15 * time.Second,
			LinkPingTimeout: 10 * time.Second,
		},
		settings: Settings{Dial: &tree.Value[*astral.Bool]{}},
	}

	if dial != nil {
		if err := mod.settings.Dial.Set(astral.NewContext(nil), dial); err != nil {
			t.Fatalf("set dial: %v", err)
		}
	}

	return mod
}

// dialListener returns a loopback listener and its tcp endpoint.
func dialListener(t *testing.T) (net.Listener, *apitcp.Endpoint) {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { listener.Close() })

	endpoint, err := apitcp.ParseEndpoint(listener.Addr().String())
	if err != nil {
		t.Fatalf("ParseEndpoint: %v", err)
	}

	return listener, endpoint
}

// TestDialRejectsOtherNetworks pins that an endpoint of another network is
// unsupported.
func TestDialRejectsOtherNetworks(t *testing.T) {
	endpoint, err := kcp.ParseEndpoint("192.0.2.1:1792")
	if err != nil {
		t.Fatalf("ParseEndpoint: %v", err)
	}

	conn, err := dialModule(t, nil).Dial(astral.NewContext(nil), endpoint)

	if !errors.Is(err, exonetmod.ErrUnsupportedNetwork) {
		t.Fatalf("err = %v; want ErrUnsupportedNetwork", err)
	}
	if conn != nil {
		t.Errorf("conn = %v; want nil", conn)
	}
}

// TestDialRefusesWhenDialIsOff pins that dial=false refuses before any
// connection attempt. The endpoint is a closed port, so a dial that went out
// would fail with a different error.
func TestDialRefusesWhenDialIsOff(t *testing.T) {
	listener, endpoint := dialListener(t)
	listener.Close()

	off := astral.Bool(false)
	conn, err := dialModule(t, &off).Dial(astral.NewContext(nil), endpoint)

	if !errors.Is(err, exonetmod.ErrDisabledNetwork) {
		t.Fatalf("err = %v; want ErrDisabledNetwork", err)
	}
	if conn != nil {
		t.Errorf("conn = %v; want nil", conn)
	}
}

// TestDialConnectsToListener pins that an unset or true dial setting dials the
// endpoint and wraps the conn as outbound with the configured keepalive.
func TestDialConnectsToListener(t *testing.T) {
	on := astral.Bool(true)

	var tests = []struct {
		name string
		dial *astral.Bool
	}{
		{"dial unset", nil},
		{"dial on", &on},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			listener, endpoint := dialListener(t)
			mod := dialModule(t, test.dial)

			accepted := make(chan net.Conn, 1)
			go func() {
				c, err := listener.Accept()
				if err != nil {
					c = nil
				}
				accepted <- c
			}()

			conn, err := mod.Dial(astral.NewContext(nil), endpoint)
			if err != nil {
				t.Fatalf("Dial: %v", err)
			}
			t.Cleanup(func() { conn.Close() })

			if peer := <-accepted; peer != nil {
				t.Cleanup(func() { peer.Close() })
			} else {
				t.Fatal("listener accepted no connection")
			}

			if !conn.Outbound() {
				t.Error("Outbound = false; want true")
			}
			if got := conn.RemoteEndpoint().Address(); got != listener.Addr().String() {
				t.Errorf("RemoteEndpoint = %v; want %v", got, listener.Addr())
			}
			if got, want := conn.(exonetmod.KeepaliveConn).LinkKeepalive(), mod.config.linkKeepalive(); got != want {
				t.Errorf("LinkKeepalive = %v; want %v", got, want)
			}
		})
	}
}

// TestDialFailsOnClosedPort pins that a refused connection returns an error
// and no conn.
func TestDialFailsOnClosedPort(t *testing.T) {
	listener, endpoint := dialListener(t)
	listener.Close()

	conn, err := dialModule(t, nil).Dial(astral.NewContext(nil), endpoint)

	if err == nil {
		t.Fatal("err = nil; want a dial error")
	}
	if errors.Is(err, exonetmod.ErrDisabledNetwork) || errors.Is(err, exonetmod.ErrUnsupportedNetwork) {
		t.Errorf("err = %v; want a network error", err)
	}
	if conn != nil {
		t.Errorf("conn = %v; want nil", conn)
	}
}
