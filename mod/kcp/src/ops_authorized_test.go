package kcp

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"strings"
	"testing"
	"time"

	kcpapi "github.com/astralp2p/astral-go/api/kcp"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	kcpmod "github.com/astralp2p/astrald/mod/kcp"
)

const opsTestAddr = "192.0.2.1:40000"

// authorizedOps builds a Module whose auth module admits every caller.
func authorizedOps() (*Module, *recordingAuth) {
	authority := &recordingAuth{verdict: true}
	return &Module{Deps: Deps{Auth: authority}}, authority
}

// opsAnswers waits for the op to close the connection and decodes every object
// it sent.
func opsAnswers(t *testing.T, w *recordingWriter) []astral.Object {
	t.Helper()

	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never closed the connection")
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	var out []astral.Object
	rx := channel.NewReceiver(bytes.NewReader(w.buf.Bytes()))
	for {
		obj, err := rx.Receive()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("decode answer: %v", err)
		}
		out = append(out, obj)
	}
}

// requireAck fails unless the op answered with exactly one ack.
func requireAck(t *testing.T, w *recordingWriter) {
	t.Helper()

	got := opsAnswers(t, w)
	if len(got) != 1 {
		t.Fatalf("op sent %d objects (%v); want one ack", len(got), got)
	}
	if _, ok := got[0].(*astral.Ack); !ok {
		t.Fatalf("op answered %v; want an ack", got[0])
	}
}

// requireErrorText fails unless the op answered with exactly one error_message
// whose text contains want.
func requireErrorText(t *testing.T, w *recordingWriter, want string) {
	t.Helper()

	got := opsAnswers(t, w)
	if len(got) != 1 {
		t.Fatalf("op sent %d objects (%v); want one error_message", len(got), got)
	}
	msg, ok := got[0].(*astral.ErrorMessage)
	if !ok {
		t.Fatalf("op answered %v; want an error_message", got[0])
	}
	if !strings.Contains(msg.Error(), want) {
		t.Fatalf("op answered %q; want text containing %q", msg.Error(), want)
	}
}

// runOp routes one query to fn as caller and returns the caller's end.
func runOp(t *testing.T, fn any, queryString string) *recordingWriter {
	t.Helper()

	w := newRecordingWriter()
	if err := route(t, fn, astral.GenerateIdentity(), queryString, w); err != nil {
		t.Fatalf("route: %v", err)
	}
	return w
}

func requireOpsMappings(t *testing.T, mod *Module, want map[astral.String8]astral.Uint16) {
	t.Helper()

	if got := mod.GetEndpointsMappings(); !maps.Equal(got, want) {
		t.Errorf("mappings = %v; want %v", got, want)
	}
}

func TestOpSetEndpointLocalPortRefusesInvalidEndpoint(t *testing.T) {
	mod, _ := authorizedOps()

	w := runOp(t, mod.OpSetEndpointLocalPort, "kcp.set_endpoint_local_port?endpoint=bogus&local_port=40001")

	requireErrorText(t, w, kcpapi.ErrInvalidEndpoint.Error())
	requireOpsMappings(t, mod, map[astral.String8]astral.Uint16{})
}

func TestOpSetEndpointLocalPortKeepsExistingMappingWithoutReplace(t *testing.T) {
	mod, _ := authorizedOps()
	if err := mod.SetEndpointLocalSocket(*mustOpsEndpoint(t), 40001, false); err != nil {
		t.Fatalf("seed mapping: %v", err)
	}

	w := runOp(t, mod.OpSetEndpointLocalPort, "kcp.set_endpoint_local_port?endpoint="+opsTestAddr+"&local_port=40009&replace=false")

	requireErrorText(t, w, kcpmod.ErrEndpointLocalSocketExists.Error())
	requireOpsMappings(t, mod, map[astral.String8]astral.Uint16{opsTestAddr: 40001})
}

func TestOpSetEndpointLocalPortReplacesMapping(t *testing.T) {
	mod, _ := authorizedOps()
	if err := mod.SetEndpointLocalSocket(*mustOpsEndpoint(t), 40001, false); err != nil {
		t.Fatalf("seed mapping: %v", err)
	}

	w := runOp(t, mod.OpSetEndpointLocalPort, "kcp.set_endpoint_local_port?endpoint="+opsTestAddr+"&local_port=40009&replace=true")

	requireAck(t, w)
	requireOpsMappings(t, mod, map[astral.String8]astral.Uint16{opsTestAddr: 40009})
}

func TestOpRemoveEndpointLocalPortRefusesInvalidEndpoint(t *testing.T) {
	mod, _ := authorizedOps()
	if err := mod.SetEndpointLocalSocket(*mustOpsEndpoint(t), 40001, false); err != nil {
		t.Fatalf("seed mapping: %v", err)
	}

	w := runOp(t, mod.OpRemoveEndpointLocalPort, "kcp.remove_endpoint_local_port?endpoint=not-an-endpoint")

	requireErrorText(t, w, kcpapi.ErrInvalidEndpoint.Error())
	requireOpsMappings(t, mod, map[astral.String8]astral.Uint16{opsTestAddr: 40001})
}

func TestOpRemoveEndpointLocalPortDropsMapping(t *testing.T) {
	mod, _ := authorizedOps()
	if err := mod.SetEndpointLocalSocket(*mustOpsEndpoint(t), 40001, false); err != nil {
		t.Fatalf("seed mapping: %v", err)
	}

	w := runOp(t, mod.OpRemoveEndpointLocalPort, "kcp.remove_endpoint_local_port?endpoint="+opsTestAddr)

	requireAck(t, w)
	requireOpsMappings(t, mod, map[astral.String8]astral.Uint16{})
}

func TestOpListEndpointLocalMappingsSendsEveryMappingThenEOS(t *testing.T) {
	mod, _ := authorizedOps()
	mod.ephemeralPortMappings.Set("192.0.2.1:40000", 40001)
	mod.ephemeralPortMappings.Set("192.0.2.2:40000", 40002)

	w := runOp(t, mod.OpListEndpointLocalMappings, "kcp.list_endpoint_local_mappings")

	got := opsAnswers(t, w)
	if len(got) != 3 {
		t.Fatalf("op sent %d objects (%v); want two mappings and an eos", len(got), got)
	}
	if _, ok := got[2].(*astral.EOS); !ok {
		t.Fatalf("last object = %v; want eos", got[2])
	}

	listed := map[astral.String8]astral.Uint16{}
	for _, obj := range got[:2] {
		m, ok := obj.(*kcpapi.EndpointLocalMapping)
		if !ok {
			t.Fatalf("listed %v; want an endpoint_local_mapping", obj)
		}
		listed[m.Address] = m.Port
	}
	want := map[astral.String8]astral.Uint16{"192.0.2.1:40000": 40001, "192.0.2.2:40000": 40002}
	if !maps.Equal(listed, want) {
		t.Errorf("listed %v; want %v", listed, want)
	}
}

func TestOpNewEphemeralListenerRegistersListener(t *testing.T) {
	mod, _ := authorizedOps()
	ctx, cancel := astral.NewContext(nil).WithCancel()
	mod.ctx = ctx
	mod.log = log.New(astral.GenerateIdentity())
	port := astral.Uint16(reserveUDPPort(t))
	// why: the op leaves a server running on mod.ctx, and the test owns its port.
	t.Cleanup(func() {
		cancel()
		if srv, ok := mod.ephemeralListeners.Get(port); ok {
			srv.Close()
		}
	})

	w := runOp(t, mod.OpNewEphemeralListener, "kcp.new_ephemeral_listener?port="+port.String())

	requireAck(t, w)
	if _, ok := mod.ephemeralListeners.Get(port); !ok {
		t.Errorf("no ephemeral listener registered on port %v", port)
	}
}

func TestOpNewEphemeralListenerRefusesRegisteredPort(t *testing.T) {
	mod, _ := authorizedOps()
	// note: the server is never run, so the port is only registered and not bound.
	mod.ephemeralListeners.Set(40000, NewServer(mod, 40000, nil, 0))

	w := runOp(t, mod.OpNewEphemeralListener, "kcp.new_ephemeral_listener?port=40000")

	requireErrorText(t, w, kcpmod.ErrEphemeralListenerExists.Error())
}

func TestOpCloseEphemeralListenerRefusesUnknownPort(t *testing.T) {
	mod, _ := authorizedOps()

	w := runOp(t, mod.OpCloseEphemeralListener, "kcp.close_ephemeral_listener?port=40000")

	requireErrorText(t, w, kcpmod.ErrEphemeralListenerNotExist.Error())
}

func TestOpCloseEphemeralListenerClosesRegisteredListener(t *testing.T) {
	mod, _ := authorizedOps()
	srv := NewServer(mod, 40000, nil, 0)
	mod.ephemeralListeners.Set(40000, srv)

	w := runOp(t, mod.OpCloseEphemeralListener, "kcp.close_ephemeral_listener?port=40000")

	requireAck(t, w)
	select {
	case <-srv.Done():
	default:
		t.Error("the listener stayed open")
	}
	if _, ok := mod.ephemeralListeners.Get(40000); ok {
		t.Error("the listener stayed registered")
	}
}

func mustOpsEndpoint(t *testing.T) *kcpapi.Endpoint {
	t.Helper()

	e, err := kcpapi.ParseEndpoint(opsTestAddr)
	if err != nil {
		t.Fatalf("ParseEndpoint(%q): %v", opsTestAddr, err)
	}
	return e
}
