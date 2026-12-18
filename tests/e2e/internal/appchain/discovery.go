package appchain

import (
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
)

// Advertise registers a provider app named label on host and advertises
// service on it, private, until the returned stop runs.
//
// why private: an open provider is shown to every app of a host that holds a
// discovery right on the provider's node, the apps without a clause of their
// own included (mod/services visibility.go, `isSwarmCaller`); a private one is
// shown to the User alone, since no contract grants an app discovery.
func Advertise(ctx *astral.Context, host provider.Node, label, service string) (*App, func(), error) {
	p, err := Register(ctx, host, label)
	if err != nil {
		return nil, nil, err
	}
	b, err := servicescli.New(nil, p.Client).AdvertiseOpen(ctx, []string{service}, false,
		func(*astral.Context, *astral.Identity, string) (*services.Update, error) {
			return &services.Update{Available: true}, nil
		})
	if err != nil {
		return nil, nil, fmt.Errorf("advertise %q on %v: %w", service, p.HostID, err)
	}
	return p, func() { _ = b.Close() }, nil
}

// Discover runs one swarm discovery of service as a, bounded by readTimeout.
func (a *App) Discover(ctx *astral.Context, service string) provider.Discovery {
	dctx, cancel := ctx.WithTimeout(readTimeout)
	defer cancel()
	return provider.DiscoverOnce(dctx, a.Client, services.ReachSwarm, service)
}

// AwaitDiscovery discovers service as a until ok holds of the result, and fails
// with the last result when none does within Within.
//
// why a retry: a discovery that comes back incomplete says nothing of what the
// provider's node authorizes, such as a carry the swarm state sync has not
// readied yet.
func (a *App) AwaitDiscovery(ctx *astral.Context, service string, ok func(provider.Discovery) bool) error {
	deadline := time.Now().Add(Within)
	for {
		d := a.Discover(ctx, service)
		if ok(d) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the discovery of %q as %v within %v: providers %v, not granted %v, complete %v, err %v", service, a.ID, Within, d.Providers, d.NotGranted, d.Complete(), d.Err)
		}
		time.Sleep(retryEvery)
	}
}

// CheckDiscoveryHidden records in checks whether the discovery of service as a
// shows no provider and names service not granted.
func (a *App) CheckDiscoveryHidden(ctx *astral.Context, checks *provider.Checks, step, service string) error {
	err := a.AwaitDiscovery(ctx, service, func(d provider.Discovery) bool { return d.Hidden(service) })
	return checks.Check(step, err == nil, "%v", err)
}

// CheckUserFinds records in checks whether the discovery of service as the User,
// through user, shows p alone and names nothing not granted. The User holds
// discovery of every service (mod/user authorizers), so it is the caller that
// sees a private provider; no contract grants an app that.
func CheckUserFinds(ctx *astral.Context, user *astrald.Client, checks *provider.Checks, step, service string, p *astral.Identity) error {
	deadline := time.Now().Add(Within)
	for {
		dctx, cancel := ctx.WithTimeout(readTimeout)
		d := provider.DiscoverOnce(dctx, user, services.ReachSwarm, service)
		cancel()
		if d.Finds(p) {
			return checks.Check(step, true, "")
		}
		if time.Now().After(deadline) {
			return checks.Check(step, false, "the discovery of %q as the User within %v: providers %v, not granted %v, complete %v, err %v", service, Within, d.Providers, d.NotGranted, d.Complete(), d.Err)
		}
		time.Sleep(retryEvery)
	}
}
