package apphost

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// appGroups returns the app groups of the swarm, the oldest first, with no members. Each has a name of its own: two
// nodes that do not see each other may create the same name, and then the older group keeps it, and the other one gets
// the first free number after it, such as "Home wiki 2".
//
// why at read: SwarmState admits both groups whatever order they arrive in, and every node that holds them gives them
// the same names.
// why WasSwarmMember: the set may still hold groups of a former user's swarm, and an expulsion must not rename the
// groups that stay.
// note: the host states CreatedAt, so a member can take the plain name for its own group. Only the ID is certain.
func (mod *Module) appGroups(ctx *astral.Context) (groups []*apphost.AppGroupInfo, err error) {
	hosts := map[astral.ObjectID]*astral.Identity{}
	err = mod.User.SwarmEach(ctx, func(id *astral.ObjectID, obj astral.Object) bool {
		if g, ok := obj.(*apphost.SignedAppGroup); ok && !g.IsNil() {
			hosts[*id] = g.Host
			groups = append(groups, &apphost.AppGroupInfo{ID: id, Name: g.Name, Purpose: g.Purpose, CreatedBy: g.CreatedBy, CreatedAt: g.CreatedAt})
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	groups = slices.DeleteFunc(groups, func(g *apphost.AppGroupInfo) bool { return !mod.User.WasSwarmMember(hosts[*g.ID]) })
	slices.SortFunc(groups, func(a, b *apphost.AppGroupInfo) int {
		return cmp.Or(a.CreatedAt.Time().Compare(b.CreatedAt.Time()), cmp.Compare(a.ID.String(), b.ID.String()))
	})

	// why next: a name given stays taken, so the numbers below it are never free again.
	taken, next := map[astral.String8]bool{}, map[astral.String8]int{}
	for _, g := range groups {
		name := g.Name
		for n := max(next[name], 2); taken[g.Name]; n++ {
			g.Name = astral.String8(fmt.Sprintf("%v %v", name, n))
			next[name] = n + 1
		}
		taken[g.Name] = true
	}
	return groups, nil
}

// appGroupNamed returns the group with the name, or nil.
func appGroupNamed(groups []*apphost.AppGroupInfo, name string) *apphost.AppGroupInfo {
	i := slices.IndexFunc(groups, func(g *apphost.AppGroupInfo) bool { return string(g.Name) == name })
	if i < 0 {
		return nil
	}
	return groups[i]
}

// addGroupMembers sets the Members of each group: its creator and the subjects of the contracts that name it, those
// that are members now.
func (mod *Module) addGroupMembers(ctx *astral.Context, groups []*apphost.AppGroupInfo) error {
	contracts, err := mod.Auth.SignedContracts().
		WithAction(&apphost.AppGroupMemberRole{}).
		Find(ctx.ExcludeZone(astral.ZoneNetwork))
	if err != nil {
		return err
	}
	for _, g := range groups {
		apps := []*astral.Identity{g.CreatedBy}
		role := &apphost.AppGroupMemberRole{GroupID: g.ID}
		for _, c := range contracts {
			if slices.ContainsFunc(c.Clauses, func(p *auth.Clause) bool { return p.Allows(role) }) && !slices.ContainsFunc(apps, c.Subject.IsEqual) {
				apps = append(apps, c.Subject)
			}
		}
		for _, app := range apps {
			if mod.isGroupMember(ctx, app, g.ID) {
				g.Members = append(g.Members, app)
			}
		}
	}
	return nil
}

// isGroupMember reports whether app is a member of the group now.
//
// why the hosted role too: the contract of a member names its approver and not its host, so an app whose host was
// expelled still holds AppGroupMemberRole.
func (mod *Module) isGroupMember(ctx *astral.Context, app *astral.Identity, groupID *astral.ObjectID) bool {
	return mod.Auth.Authorize(ctx, &apphost.HostedIdentityRole{RoleCheck: auth.RoleCheck{Check: auth.NewCheck(app)}}) &&
		mod.Auth.Authorize(ctx, &apphost.AppGroupMemberRole{RoleCheck: auth.RoleCheck{Check: auth.NewCheck(app)}, GroupID: groupID})
}

// createdGroup passes the creator of a group as its member, with no contract.
//
// why the direct caller only: above it the creator would be the issuer of a contract, and only a swarm manager lets an
// app into a group.
func (mod *Module) createdGroup(ctx *astral.Context, a *apphost.AppGroupMemberRole) bool {
	if a.GroupID == nil || mod.User == nil || authmod.HopsBelow(ctx) > 0 {
		return false
	}
	obj, _ := mod.User.SwarmGet(a.GroupID)
	g, ok := obj.(*apphost.SignedAppGroup)
	return ok && !g.IsNil() && g.CreatedBy.IsEqual(a.Actor())
}

// groupMemberClause returns the clause that makes the subject of its contract a member of the group.
func groupMemberClause(groupID *astral.ObjectID) (*auth.Clause, error) {
	constraints := astral.NewBundle()
	if err := constraints.Append(groupID); err != nil {
		return nil, err
	}
	return &auth.Clause{Type: astral.String8(apphost.AppGroupMemberRole{}.ObjectType()), Constraints: constraints}, nil
}

// approveGroupJoin approves the request of an app to join a group with the contract that makes it a member. It refuses
// the request of an app whose host is a member no more.
func (mod *Module) approveGroupJoin(ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, req astral.Object) ([]astral.Object, error) {
	r, _ := req.(*apphost.SignedAppGroupJoinRequest)
	if r.IsNil() {
		return nil, ErrNoGroupOfRequest
	}
	obj, _ := mod.User.SwarmGet(r.GroupID)
	if g, ok := obj.(*apphost.SignedAppGroup); !ok || g.IsNil() {
		return nil, ErrNoGroupOfRequest
	}
	if !mod.Auth.Authorize(ctx, &apphost.HostedIdentityRole{RoleCheck: auth.RoleCheck{Check: auth.NewCheck(r.FiledBy)}}) {
		return nil, ErrAppNotHosted
	}
	clause, err := groupMemberClause(r.GroupID)
	if err != nil {
		return nil, err
	}
	return mod.User.ApproveWithContract(ctx, signer, id, &auth.Contract{Subject: r.FiledBy, Clauses: []*auth.Clause{clause}})
}

// refuseAppCaller returns the refusal of a query that does not come from an app this node hosts, or nil. webOrigin is
// the web origin of the query, read before the op accepted it.
//
// why the gates of apphost.request_contract: the op signs for the app, so a caller off a link or a web page, which
// cannot be told from the app, is refused.
func (mod *Module) refuseAppCaller(ctx *astral.Context, app *astral.Identity, origin, webOrigin string) astral.Error {
	switch {
	case origin == astral.OriginNetwork:
		return astral.NewErrOriginNotAllowed(origin)
	case webOrigin != "":
		return astral.NewErrOriginNotAllowed(webOrigin)
	// why: a local caller carrying no identity is promoted to this node (core/router.go).
	case app.IsEqual(mod.node.Identity()):
		return auth.ErrNotPermitted
	case !mod.Auth.Authorize(ctx, &apphost.HostedIdentityRole{RoleCheck: auth.RoleCheck{Check: auth.NewCheck(app)}}):
		return auth.ErrNotPermitted
	case mod.User == nil || mod.User.Identity() == nil:
		return astral.Err(ErrNoUser)
	}
	return nil
}
