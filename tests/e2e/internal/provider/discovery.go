package provider

import (
	"slices"

	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
)

// Discovery is one discovery read to its end: the providers it showed, the
// updates they came in, the services it named not granted, its initial
// outcome and the error that ended it.
type Discovery struct {
	Providers  []*astral.Identity
	Updates    []*services.Update
	NotGranted []string
	Outcome    *servicescli.InitialOutcome
	Err        error
}

// DiscoverOnce runs one discovery of names with reach through c and reads it
// to its end. A ctx with a deadline bounds the read.
func DiscoverOnce(ctx *astral.Context, c *astrald.Client, reach services.Reach, names ...string) Discovery {
	events, err := servicescli.New(nil, c).DiscoverIn(ctx, reach, names, false)
	if err != nil {
		return Discovery{Err: err}
	}
	var d Discovery
	for ev := range events {
		switch {
		case ev.Update != nil && bool(ev.Update.Available):
			d.Providers = append(d.Providers, ev.Update.ProviderID)
			d.Updates = append(d.Updates, ev.Update)
		case ev.NotGranted != nil:
			d.NotGranted = ev.NotGranted
		case ev.Initial != nil:
			d.Outcome = ev.Initial
		case ev.Err != nil:
			d.Err = ev.Err
		}
	}
	return d
}

// Complete reports whether the discovery ended without an error and its
// initial outcome is complete.
func (d Discovery) Complete() bool { return d.Err == nil && d.Outcome != nil && d.Outcome.Complete }

// Hidden reports whether d shows no provider and names service as not granted:
// the caller holds no clause for it. d is complete when the provider's node
// answered the carry, and incomplete when it refused it, as it does before it
// holds the caller's hosted identity contract.
func (d Discovery) Hidden(service string) bool {
	return d.Err == nil && len(d.Providers) == 0 && slices.Contains(d.NotGranted, service)
}

// Finds reports whether d is a complete discovery, with no service not
// granted, that shows p alone.
func (d Discovery) Finds(p *astral.Identity) bool {
	return d.Complete() && len(d.NotGranted) == 0 && len(d.Providers) == 1 && d.Providers[0].IsEqual(p)
}
