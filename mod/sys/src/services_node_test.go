package sys_test

import (
	"testing"

	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	sysmod "github.com/astralp2p/astrald/mod/sys"
	syssrc "github.com/astralp2p/astrald/mod/sys/src"
	"github.com/astralp2p/astrald/mod/user"
)

// TestASwarmFollowReceivesTheDeviceFacts: a follow of sys on one node of a user
// holds an offering of each of the user's nodes, by the node's identity, and
// receives a change the platform of the other node reports.
func TestASwarmFollowReceivesTheDeviceFacts(t *testing.T) {
	stamped := core.DeviceClass
	core.DeviceClass = "mobile"
	t.Cleanup(func() { core.DeviceClass = stamped })

	phone := &sysmod.Platform{}
	phone.Update(func(f *sysmod.PlatformFacts) {
		f.OSVersion, f.MemoryTotal, f.PowerSource = "Android 15", 8<<30, sysapi.SourceExternal
		f.BatteryReported, f.Battery = true, &sysapi.Battery{Level: 83, State: sysapi.BatteryCharging}
	})
	config := nodetest.Config{"user": "", "apphost": ""}
	a := nodetest.Run(t, config)
	syssrc.HostPlatform = phone
	b := nodetest.Run(t, config)
	syssrc.HostPlatform = nil
	userID := joinSwarm(t, a, b)

	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	client := servicescli.New(a.Identity(), core.NewClientAs(a.Node, userID))
	watch, err := client.WatchIn(ctx, services.ReachSwarm, []string{sysapi.Service})
	if err != nil {
		t.Fatalf("follow sys: %v", err)
	}
	defer watch.Close()

	nodetest.WaitFor(t, "an offering of both nodes", func() bool {
		return factsOf(watch, a.Identity()) != nil && factsOf(watch, b.Identity()) != nil
	})
	if n := len(watch.Offerings()); n != 2 {
		t.Fatalf("the follow holds %v offerings; want 2", n)
	}
	checkPhone(t, factsOf(watch, b.Identity()))
	if got := factsOf(watch, a.Identity())["mod.sys.os_version"]; got != nil && got.(*sysapi.OSVersion).Version == "Android 15" {
		t.Fatal("node a offers the facts the platform of b reported")
	}

	phone.Update(func(f *sysmod.PlatformFacts) {
		f.PowerSource, f.Battery = sysapi.SourceBattery, &sysapi.Battery{Level: 83, State: sysapi.BatteryDischarging}
	})
	nodetest.WaitFor(t, "the unplugged charger of b on a", func() bool {
		facts := factsOf(watch, b.Identity())
		battery, ok := facts["mod.sys.battery"].(*sysapi.Battery)
		return ok && battery.State == sysapi.BatteryDischarging &&
			facts["mod.sys.power_source"].(*sysapi.PowerSource).Source == sysapi.SourceBattery
	})
}

// checkPhone checks the offering of the node with the platform facts.
func checkPhone(t *testing.T, facts map[string]astral.Object) {
	t.Helper()
	if len(facts) != 8 {
		t.Fatalf("%v attachments; want 8: %v", len(facts), facts)
	}
	if got := facts["mod.sys.device_class"].(*sysapi.DeviceClass).Class; got != "mobile" {
		t.Errorf("class %q; want the stamped mobile", got)
	}
	if got := facts["mod.sys.os_version"].(*sysapi.OSVersion).Version; got != "Android 15" {
		t.Errorf("os version %q; want Android 15", got)
	}
	if got := facts["mod.sys.hardware"].(*sysapi.Hardware); got.CPUCores == 0 || got.MemoryTotal != 8<<30 {
		t.Errorf("hardware %+v; want some cores and 8 GiB", got)
	}
	if got := facts["mod.sys.battery"].(*sysapi.Battery); got.Level != 80 || got.State != sysapi.BatteryCharging {
		t.Errorf("battery %+v; want 80, charging", got)
	}
	if got := facts["mod.sys.astrald_version"].(*sysapi.AstraldVersion).Version; string(got) != core.BuildVersion() {
		t.Errorf("version %q; want %q", got, core.BuildVersion())
	}
}

// factsOf returns the attachments of the sys offering of node by type, or nil.
func factsOf(watch *servicescli.Watcher, node *astral.Identity) map[string]astral.Object {
	for _, u := range watch.Offerings() {
		if u.ProviderID.IsEqual(node) && u.Info != nil {
			facts := map[string]astral.Object{}
			for _, o := range u.Info.Objects() {
				facts[o.ObjectType()] = o
			}
			return facts
		}
	}
	return nil
}

// joinSwarm claims a and b for one user, links them and returns the user.
func joinSwarm(t *testing.T, a, b *nodetest.Node) *astral.Identity {
	t.Helper()
	claim := a.Bootstrap("")
	b.Bootstrap(string(claim.Mnemonic))

	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	// why: nodes claimed apart admit each other only by the membership they hold.
	for _, pair := range [][2]*nodetest.Node{{a, b}, {b, a}} {
		holder, held := pair[0], pair[1]
		info, err := held.User(held.Identity()).Info(ctx)
		if err != nil {
			t.Fatalf("user.info of %v: %v", held.Identity(), err)
		}
		if _, err := holder.Modules().Find("user").(user.Module).SwarmAdd(ctx, info.Contract); err != nil {
			t.Fatalf("add the contract of %v: %v", held.Identity(), err)
		}
	}
	a.AddEndpoint(b)
	b.AddEndpoint(a)
	nodetest.WaitFor(t, "a and b count each other as swarm members", func() bool {
		return a.InSwarm(b.Identity()) && b.InSwarm(a.Identity())
	})
	return claim.Identity
}
