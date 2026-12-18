package apphost_test

import (
	"testing"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	sysapi "github.com/astralp2p/astral-go/api/sys"
	sysclient "github.com/astralp2p/astral-go/api/sys/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	"github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	sysmod "github.com/astralp2p/astrald/mod/sys"
)

// TestProvisionAppStillServesManager: on a fresh node whose apphost.yaml names
// no policies key, sys.register_manager still provisions the manager through
// ProvisionApp. The token authenticates as the manager the node recorded, and
// the node hosts it.
func TestProvisionAppStillServesManager(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	host := n.Modules().Find(apphost.ModuleName).(apphost.Module)
	authority := n.Modules().Find(authmod.ModuleName).(authmod.Module)
	manager := n.Modules().Find(sysmod.ModuleName).(sysmod.Module)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	req := &sysapi.RegisterManagerRequest{Name: "manager"}
	token, err := sysclient.New(n.Identity(), core.NewClientAs(n.Node, n.Identity())).RegisterManager(ctx, req)
	if err != nil {
		t.Fatalf("sys.register_manager: %v", err)
	}

	if !manager.Manager().IsEqual(token.Identity) {
		t.Fatalf("the node records manager %v; want the token's %v", manager.Manager(), token.Identity)
	}
	if id, err := host.AuthenticateToken(string(token.Token)); err != nil || !id.IsEqual(token.Identity) {
		t.Fatalf("the token authenticates as %v, %v; want %v", id, err, token.Identity)
	}
	if !authority.Authorize(ctx, &apphostapi.HostedIdentityRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(token.Identity)}}) {
		t.Fatalf("the node refuses to host its manager %v", token.Identity)
	}
}
