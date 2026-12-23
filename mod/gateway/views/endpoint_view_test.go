package gateway

import (
	"regexp"
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/api/gateway"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/fmt"
)

var viewAnsi = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func viewPlain(s string) string { return viewAnsi.ReplaceAllString(s, "") }

func TestEndpointViewRendersGatewayThenTarget(t *testing.T) {
	gatewayID := astral.GenerateIdentity()
	targetID := astral.GenerateIdentity()

	out := (&EndpointView{Endpoint: &gateway.Endpoint{GatewayID: gatewayID, TargetID: targetID}}).Render()

	want := "gw:" + gatewayID.String() + ":" + targetID.String()
	if got := viewPlain(out); got != want {
		t.Fatalf("Render = %q, want %q", got, want)
	}
}

// The package registers the view, so printing an endpoint renders through it.
func TestFmtRendersEndpointThroughEndpointView(t *testing.T) {
	gatewayID := astral.GenerateIdentity()
	targetID := astral.GenerateIdentity()
	endpoint := &gateway.Endpoint{GatewayID: gatewayID, TargetID: targetID}

	got := fmt.Sprintf("%v", endpoint)

	if want := (&EndpointView{Endpoint: endpoint}).Render(); got != want {
		t.Fatalf("Sprintf = %q, want %q", got, want)
	}
	if !strings.HasPrefix(viewPlain(got), "gw:") {
		t.Fatalf("Sprintf = %q, want a gw: prefix", got)
	}
}
