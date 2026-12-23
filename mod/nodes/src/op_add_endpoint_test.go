package nodes

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

// opAddEndpointModule returns a module with an empty endpoint table, a
// directory that resolves every name to target (or fails with dirErr) and an
// exonet module that parses tcp endpoints only.
func opAddEndpointModule(t *testing.T, target *astral.Identity, dirErr error) *Module {
	t.Helper()
	mod := opLinksModule()
	mod.log = log.New(astral.GenerateIdentity())
	mod.Deps.Dir = &resolvingDir{id: target, err: dirErr}
	mod.Deps.Exonet = &parsingExonet{}
	mod.db = testEndpointDB(t)
	return mod
}

// requireNoEndpointRow fails if the table holds a row for id.
func requireNoEndpointRow(t *testing.T, mod *Module, id *astral.Identity) {
	t.Helper()
	rows, err := mod.db.FindEndpoints(id)
	if err != nil {
		t.Fatalf("find endpoints: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("table holds %d rows for the identity; want none", len(rows))
	}
}

// TestOpAddEndpointRefusals: a directory error, the zero identity, an endpoint
// without a network separator and an unparsable network are each answered with
// an error_message, and none stores a row.
func TestOpAddEndpointRefusals(t *testing.T) {
	errDir := errors.New("directory unavailable")
	cases := []struct {
		name     string
		dirErr   error
		target   *astral.Identity
		endpoint string
		want     string
	}{
		{"directory error", errDir, nil, "tcp:192.0.2.1:1791", errDir.Error()},
		{"zero identity", nil, &astral.Identity{}, "tcp:192.0.2.1:1791", "missing identity"},
		{"endpoint without colon", nil, astral.GenerateIdentity(), "tcp", "invalid endpoint"},
		{"unparsable network", nil, astral.GenerateIdentity(), "udp:1.2.3.4:5", errors.ErrUnsupported.Error()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mod := opAddEndpointModule(t, tc.target, tc.dirErr)

			w := newRecordingWriter()
			q := "nodes.add_endpoint?identity=peer&endpoint=" + tc.endpoint
			if err := route(t, mod.OpAddEndpoint, astral.GenerateIdentity(), q, w); err != nil {
				t.Fatalf("route: %v", err)
			}

			if got := w.refusal(t); got != tc.want {
				t.Fatalf("answered %q; want %q", got, tc.want)
			}
			if tc.target != nil {
				requireNoEndpointRow(t, mod, tc.target)
			}
		})
	}
}

// TestOpAddEndpointStoresManualRowWithNinetyDayTTL: a tcp endpoint answers Ack
// and stores one manual row that expires in about 90 days.
func TestOpAddEndpointStoresManualRowWithNinetyDayTTL(t *testing.T) {
	target := astral.GenerateIdentity()
	mod := opAddEndpointModule(t, target, nil)

	before := time.Now()
	w := newRecordingWriter()
	q := "nodes.add_endpoint?identity=peer&endpoint=tcp:192.0.2.1:1791"
	if err := route(t, mod.OpAddEndpoint, astral.GenerateIdentity(), q, w); err != nil {
		t.Fatalf("route: %v", err)
	}
	after := time.Now()

	got := w.answers(t)
	if len(got) != 1 {
		t.Fatalf("answered %d objects (%v); want one ack", len(got), got)
	}
	if _, ok := got[0].(*astral.Ack); !ok {
		t.Fatalf("answered %v; want an ack", got[0])
	}

	rows, err := mod.db.FindEndpoints(target)
	if err != nil {
		t.Fatalf("find endpoints: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("table holds %d rows; want one", len(rows))
	}
	row := rows[0]
	if row.Network != "tcp" || row.Address != "192.0.2.1:1791" {
		t.Errorf("row is %v:%v; want tcp:192.0.2.1:1791", row.Network, row.Address)
	}
	if !row.Manual {
		t.Error("row is not manual")
	}
	if row.ExpiresAt == nil {
		t.Fatal("row never expires; want a 90-day expiry")
	}
	const ttl = 90 * 24 * time.Hour
	// note: the TTL is stored in whole seconds, so the bracket allows one second below.
	if row.ExpiresAt.Before(before.Add(ttl-time.Second)) || row.ExpiresAt.After(after.Add(ttl+time.Second)) {
		t.Errorf("row expires at %v; want within a second of now+90d (%v..%v)", row.ExpiresAt, before.Add(ttl), after.Add(ttl))
	}
}
