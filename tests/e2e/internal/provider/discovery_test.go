package provider

import (
	"errors"
	"testing"

	servicescli "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astral-go/astral"
)

// done is the initial outcome of a discovery that every provider's node answered.
var done = &servicescli.InitialOutcome{Complete: true}

// TestDiscoveryHiddenAndFinds: a discovery is hidden when it shows no provider
// and names the service not granted, complete or not, and it finds a provider
// when it is complete, grants every service and shows that provider alone.
func TestDiscoveryHiddenAndFinds(t *testing.T) {
	p, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	for _, c := range []struct {
		name   string
		d      Discovery
		hidden bool
		finds  bool
	}{
		{"hidden", Discovery{Outcome: done, NotGranted: []string{"svc"}}, true, false},
		{"found", Discovery{Outcome: done, Providers: []*astral.Identity{p}}, false, true},
		{"hidden and incomplete", Discovery{NotGranted: []string{"svc"}}, true, false},
		{"incomplete and empty", Discovery{}, false, false},
		{"found but not granted", Discovery{Outcome: done, Providers: []*astral.Identity{p}, NotGranted: []string{"svc"}}, false, false},
		{"another provider", Discovery{Outcome: done, Providers: []*astral.Identity{other}}, false, false},
		{"two providers", Discovery{Outcome: done, Providers: []*astral.Identity{p, other}}, false, false},
		{"hidden, not for this service", Discovery{Outcome: done, NotGranted: []string{"other"}}, false, false},
		{"an error", Discovery{Outcome: done, NotGranted: []string{"svc"}, Err: errors.New("boom")}, false, false},
		{"a provider and not granted", Discovery{Outcome: done, Providers: []*astral.Identity{p}, NotGranted: []string{"svc"}}, false, false},
	} {
		if got := c.d.Hidden("svc"); got != c.hidden {
			t.Errorf("%v: Hidden = %v; want %v", c.name, got, c.hidden)
		}
		if got := c.d.Finds(p); got != c.finds {
			t.Errorf("%v: Finds = %v; want %v", c.name, got, c.finds)
		}
	}
}

// TestDiscoveryCompleteNeedsAnOutcomeAndNoError: a discovery is complete when
// its initial outcome says so and nothing ended it with an error.
func TestDiscoveryCompleteNeedsAnOutcomeAndNoError(t *testing.T) {
	for _, c := range []struct {
		name string
		d    Discovery
		want bool
	}{
		{"complete", Discovery{Outcome: done}, true},
		{"no outcome", Discovery{}, false},
		{"incomplete outcome", Discovery{Outcome: &servicescli.InitialOutcome{Incomplete: []string{"svc"}}}, false},
		{"an error", Discovery{Outcome: done, Err: errors.New("boom")}, false},
	} {
		if got := c.d.Complete(); got != c.want {
			t.Errorf("%v: Complete = %v; want %v", c.name, got, c.want)
		}
	}
}
