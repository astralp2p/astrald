package device

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/sys/src/power"
)

// TestTheOfferingHoldsTheDocumentedAttachments reads the offering back as a consumer does.
func TestTheOfferingHoldsTheDocumentedAttachments(t *testing.T) {
	full := facts{osVersion: "Ubuntu 24.04.1 LTS", memoryTotal: 1 << 34, power: power.State{
		Source: "battery", Battery: sysapi.Battery{Level: 80, State: "discharging"},
	}}
	if got, want := attachments(t, full), []string{
		"mod.sys.device_class", "mod.sys.device_os", "mod.sys.device_arch", "mod.sys.os_version",
		"mod.sys.hardware", "mod.sys.power_source", "mod.sys.battery", "mod.sys.astrald_version",
	}; !slices.Equal(got, want) {
		t.Fatalf("attachments %v; want %v", got, want)
	}

	least := []string{
		"mod.sys.device_class", "mod.sys.device_os", "mod.sys.device_arch",
		"mod.sys.hardware", "mod.sys.power_source", "mod.sys.astrald_version",
	}
	external := power.State{Source: "external"}
	if got := attachments(t, facts{power: external}); !slices.Equal(got, least) {
		t.Fatalf("attachments without os version and battery %v; want %v", got, least)
	}
	long := facts{osVersion: strings.Repeat("x", 256), power: external}
	if got := attachments(t, long); !slices.Equal(got, least) {
		t.Fatalf("attachments with an os version the type cannot hold %v; want %v", got, least)
	}
}

func attachments(t *testing.T, f facts) (types []string) {
	t.Helper()
	p := newProvider(nil, power.Read)
	p.offered.Store(&f)
	var buf bytes.Buffer
	if _, err := p.Evaluate(nil, sysapi.Service).Info.WriteTo(&buf); err != nil {
		t.Fatalf("write: %v", err)
	}
	read := astral.NewBundle()
	if _, err := read.ReadFrom(&buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	for _, o := range read.Objects() {
		types = append(types, o.ObjectType())
	}
	return types
}
