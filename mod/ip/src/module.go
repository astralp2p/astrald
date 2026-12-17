package ip

import (
	"context"
	ipmod "github.com/astralp2p/astrald/mod/ip"
	"net"
	"strings"
	"sync/atomic"
	"time"

	ipapi "github.com/astralp2p/astral-go/api/ip"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/events"
	"github.com/astralp2p/astrald/resources"
)

var _ ipmod.Module = &Module{}

type Deps struct {
	Auth   auth.Module
	Events events.Module
}

type Module struct {
	Deps
	node   astral.Node
	log    *log.Logger
	assets resources.Resources
	router routing.OpRouter

	providers sig.Set[ipmod.PublicIPCandidateProvider]

	// fingerprint caches NetworkFingerprint; nil until first computed.
	fingerprint atomic.Pointer[string]
}

func (mod *Module) Run(ctx *astral.Context) error {
	go mod.watchAddresses(ctx)

	<-ctx.Done()
	return nil
}

// LocalIPs returns the local interface addresses a node advertises as its endpoints: every
// non-loopback address except IPv6 link-local ones and those of host-only interfaces
// (container and virtual-machine bridges).
//
// why: ip.IP carries no zone, so an advertised fe80:: address can never be dialed.
func (mod *Module) LocalIPs() ([]ipapi.IP, error) {
	addrs, err := mod.localAddresses(false)
	if err != nil {
		return nil, err
	}

	hostOnly := hostOnlyIPs()

	var out []ipapi.IP
	for _, a := range addrs {
		if net.IP(a).IsLinkLocalUnicast() && net.IP(a).To4() == nil {
			continue
		}
		if hostOnly[a.String()] {
			continue
		}
		out = append(out, a)
	}
	return out, nil
}

// LocalSubnets returns the subnet of every non-loopback interface address.
func (mod *Module) LocalSubnets() ([]*net.IPNet, error) {
	return interfaceNets(false)
}

func (mod *Module) localAddresses(includeLoopback bool) (out []ipapi.IP, err error) {
	nets, err := interfaceNets(includeLoopback)
	if err != nil {
		return nil, err
	}

	for _, ipnet := range nets {
		out = append(out, ipapi.IP(ipnet.IP))
	}

	return
}

// interfaceNets returns the address and mask of every interface address,
// loopback ones only when includeLoopback is set.
func interfaceNets(includeLoopback bool) (out []*net.IPNet, err error) {
	ifaceAddrs, err := InterfaceAddrs()
	if err != nil {
		return nil, err
	}

	for _, addr := range ifaceAddrs {
		ipnet, ok := addr.(*net.IPNet)
		switch {
		case !ok:
			continue
		case ipnet.IP == nil:
			continue
		case ipnet.IP.IsLoopback() && !includeLoopback:
			continue
		}

		out = append(out, ipnet)
	}

	return
}

func (mod *Module) watchAddresses(ctx context.Context) {
	addrs, err := mod.localAddresses(false)
	if err != nil {
		mod.log.Errorv(0,
			"network interface monitoring disabled, because fetching addresses failed: %v", err)
		return
	}

	for {
		select {
		case <-time.After(3 * time.Second):
			newAddrs, err := mod.localAddresses(false)
			if err != nil {
				mod.log.Errorv(0,
					"get network addresses: %v",
					err)
			}

			removed, added := sig.SliceDiffFunc(addrs, newAddrs, func(a, b ipapi.IP) int {
				return strings.Compare(a.String(), b.String())
			})

			addrs = newAddrs

			if len(removed) > 0 || len(added) > 0 {
				mod.refreshFingerprint()
				mod.log.Logv(1, "network addresses changed. added: %v; removed: %v",
					joinIPs(added),
					joinIPs(removed),
				)
				mod.Events.Emit(&ipapi.EventNetworkAddressChanged{
					Removed: removed,
					Added:   added,
					All:     addrs,
				})
			}

		case <-ctx.Done():
			return
		}
	}
}

func (mod *Module) Router() astral.Router {
	return &mod.router
}

func (mod *Module) String() string {
	return ipmod.ModuleName
}

func joinIPs(xs []ipapi.IP) string {
	if len(xs) == 0 {
		return ""
	}
	s := make([]string, len(xs))
	for i, a := range xs {
		s[i] = a.String()
	}
	return strings.Join(s, ", ")
}
