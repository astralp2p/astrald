package apphost

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// signingKeys holds the keys of held and signs with any.
type signingKeys struct{ linkKeys }

func (signingKeys) Sign(*astral.Context, *cryptoapi.PublicKey, cryptoapi.SignableTextObject) (*cryptoapi.Signature, error) {
	return fakeSig, nil
}

// groupBy returns a stored group that host signed for app, created at a second past a fixed time.
func groupBy(host, app *astral.Identity, name string, second int64) *apphost.SignedAppGroup {
	return &apphost.SignedAppGroup{AppGroup: &apphost.AppGroup{
		Host: host, CreatedBy: app, CreatedAt: astral.Time(time.Unix(1700000000+second, 0)), Name: astral.String8(name), Purpose: "wiki",
	}, HostSig: fakeSig}
}

func clauseOf(t *testing.T, groupID *astral.ObjectID) *authapi.Clause {
	t.Helper()
	clause, err := groupMemberClause(groupID)
	if err != nil {
		t.Fatal(err)
	}
	return clause
}

// TestAppGroupNamesAreUnique: of the groups with one name the oldest keeps it, and each other one gets the first free
// number, whatever order the entries arrived in.
func TestAppGroupNamesAreUnique(t *testing.T) {
	host, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	entries := []astral.Object{
		groupBy(host, app, "Home", 1), groupBy(host, app, "Home 2", 2), groupBy(host, app, "Home", 3),
		groupBy(host, app, "Home", 4), groupBy(host, app, "Work", 5),
	}
	want := []string{"Home", "Home 2", "Home 3", "Home 4", "Work"}
	for range 2 {
		u := newContractUser(host)
		u.seeded = entries
		groups, err := (&Module{OptionalDeps: OptionalDeps{User: u}}).appGroups(astral.NewContext(nil))
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, g := range groups {
			names = append(names, string(g.Name))
		}
		if !slices.Equal(names, want) {
			t.Errorf("names %q; want %q", names, want)
		}
		if g := appGroupNamed(groups, "Home 3"); g == nil || !g.ID.IsEqual(entryID(t, groupBy(host, app, "Home", 3))) {
			t.Errorf("Home 3 is %v; want the second group created as Home", g)
		}
		entries = slices.Clone(entries)
		slices.Reverse(entries)
	}
}

// TestAppGroupsLeavesOutAFormerSwarm: a group whose host was never a member of the swarm of the current user is not
// listed and takes no name.
func TestAppGroupsLeavesOutAFormerSwarm(t *testing.T) {
	host, former := astral.GenerateIdentity(), astral.GenerateIdentity()
	u := newContractUser(host)
	u.seeded = []astral.Object{groupBy(former, former, "Home", 1), groupBy(host, host, "Home", 2)}
	groups, err := (&Module{OptionalDeps: OptionalDeps{User: u}}).appGroups(astral.NewContext(nil))
	if err != nil || len(groups) != 1 || !groups[0].CreatedBy.IsEqual(host) || groups[0].Name != "Home" {
		t.Fatalf("groups %v, %v; want the one of the current swarm, named Home", groups, err)
	}
}

// TestAppGroupCaps: an app creates at most maxAppGroupsPerApp groups, and holds at most maxOpenJoinRequestsPerApp open
// requests to join one. A call for a group it has an open request for re-attaches to it, at the cap too.
func TestAppGroupCaps(t *testing.T) {
	self := astral.GenerateIdentity()
	h := newContractHost(t, self)
	ctx := astral.NewContext(nil)
	for i := range maxAppGroupsPerApp {
		h.user.seeded = append(h.user.seeded, groupBy(self, h.app, fmt.Sprintf("Group %v", i), int64(i)))
	}
	if _, err := h.mod.createAppGroup(ctx, groupBy(self, h.app, "One more", 99).AppGroup); !errors.Is(err, ErrTooManyAppGroups) {
		t.Errorf("a group above the cap: %v; want %v", err, ErrTooManyAppGroups)
	}

	var ids []*astral.ObjectID
	for i := range maxOpenJoinRequestsPerApp {
		r := &apphost.SignedAppGroupJoinRequest{AppGroupJoinRequest: apphost.NewAppGroupJoinRequest(h.app, entryID(t, h.user.seeded[i])), FiledBySig: fakeSig}
		h.user.seeded, ids = append(h.user.seeded, r), append(ids, entryID(t, r))
	}
	if id, err := h.mod.groupJoinRequest(ctx, h.app, entryID(t, h.user.seeded[0])); err != nil || !id.IsEqual(ids[0]) {
		t.Errorf("a second call for a group: %v, %v; want the open request %v", id, err, ids[0])
	}
	if _, err := h.mod.groupJoinRequest(ctx, h.app, entryID(t, h.user.seeded[maxOpenJoinRequestsPerApp])); !errors.Is(err, ErrTooManyOpenJoinRequests) {
		t.Errorf("a request above the cap: %v; want %v", err, ErrTooManyOpenJoinRequests)
	}
}

// TestRefuseAppCaller: only an app the node hosts, over a local query of no web page, creates or joins a group.
func TestRefuseAppCaller(t *testing.T) {
	self := astral.GenerateIdentity()
	h := newContractHost(t, self)
	for name, tc := range map[string]struct {
		app         *astral.Identity
		origin, web string
		want        astral.Error
	}{
		"a hosted app":      {h.app, "", "", nil},
		"over a link":       {h.app, astral.OriginNetwork, "", astral.NewErrOriginNotAllowed(astral.OriginNetwork)},
		"from a web page":   {h.app, "", "https://example.com", astral.NewErrOriginNotAllowed("https://example.com")},
		"the node itself":   {self, "", "", authapi.ErrNotPermitted},
		"an unknown caller": {astral.GenerateIdentity(), "", "", authapi.ErrNotPermitted},
	} {
		t.Run(name, func(t *testing.T) {
			if got := h.mod.refuseAppCaller(astral.NewContext(nil), tc.app, tc.origin, tc.web); !errors.Is(got, tc.want) {
				t.Errorf("refusal %v; want %v", got, tc.want)
			}
		})
	}
}

// TestApproveGroupJoinRefuses: no approval of a request for a group SwarmState lacks, or of an app no member hosts.
func TestApproveGroupJoinRefuses(t *testing.T) {
	self := astral.GenerateIdentity()
	h := newContractHost(t, self)
	group := groupBy(self, h.app, "Home", 1)
	groupID := entryID(t, group)
	h.mod.User = &entriesUser{owner: astral.GenerateIdentity(), entries: map[astral.ObjectID]astral.Object{*groupID: group}}
	for name, tc := range map[string]struct {
		app     *astral.Identity
		groupID *astral.ObjectID
		want    error
	}{
		"no such group":         {h.app, &astral.ObjectID{Size: 1}, ErrNoGroupOfRequest},
		"an app hosted nowhere": {astral.GenerateIdentity(), groupID, ErrAppNotHosted},
	} {
		t.Run(name, func(t *testing.T) {
			req := &apphost.SignedAppGroupJoinRequest{AppGroupJoinRequest: apphost.NewAppGroupJoinRequest(tc.app, tc.groupID), FiledBySig: fakeSig}
			if out, err := h.mod.approveGroupJoin(astral.NewContext(nil), self, entryID(t, req), req); !errors.Is(err, tc.want) || out != nil {
				t.Errorf("approved with %v, %v; want %v", out, err, tc.want)
			}
		})
	}
}

// TestAppGroupAdmission: SwarmState admits a group once it holds the hosting contract from the group's host to its
// creator, and never admits one with an invalid body.
func TestAppGroupAdmission(t *testing.T) {
	host, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	hosting := func(issuer *astral.Identity, typ string) astral.Object {
		return &authapi.SignedContract{Contract: &authapi.Contract{Issuer: issuer, Subject: app, Clauses: []*authapi.Clause{{Type: astral.String8(typ)}}}}
	}
	for name, tc := range map[string]struct {
		group *apphost.SignedAppGroup
		set   []astral.Object
		want  usermod.SwarmVerdict
	}{
		"hosted by the signer":     {groupBy(host, app, "Home", 1), []astral.Object{hosting(host, hostedRoleType)}, usermod.SwarmAccept},
		"no hosting contract":      {groupBy(host, app, "Home", 1), nil, usermod.SwarmNotYet},
		"hosted by another member": {groupBy(host, app, "Home", 1), []astral.Object{hosting(astral.GenerateIdentity(), hostedRoleType)}, usermod.SwarmNotYet},
		"another contract":         {groupBy(host, app, "Home", 1), []astral.Object{hosting(host, readObjectType)}, usermod.SwarmNotYet},
		"an invalid name":          {groupBy(host, app, "", 1), []astral.Object{hosting(host, hostedRoleType)}, usermod.SwarmReject},
	} {
		t.Run(name, func(t *testing.T) {
			if got := appGroupKind.Admit(&answerView{entries: tc.set}, nil, tc.group); got != tc.want {
				t.Errorf("verdict %v; want %v", got, tc.want)
			}
		})
	}
}

// TestCreatedGroupPassesTheCreatorAlone: the creator of a group is a member of that group, and never as the issuer of a
// contract, so it lets no other app in.
func TestCreatedGroupPassesTheCreatorAlone(t *testing.T) {
	host, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	group, other := groupBy(host, app, "Home", 1), groupBy(host, host, "Work", 2)
	id, otherID := entryID(t, group), entryID(t, other)
	mod := &Module{OptionalDeps: OptionalDeps{User: &entriesUser{owner: host, entries: map[astral.ObjectID]astral.Object{*id: group, *otherID: other}}}}
	ctx := astral.NewContext(nil)
	role := func(actor *astral.Identity, id *astral.ObjectID) *apphost.AppGroupMemberRole {
		return &apphost.AppGroupMemberRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(actor)}, GroupID: id}
	}

	if !mod.createdGroup(ctx, role(app, id)) {
		t.Error("the creator is no member of its group")
	}
	if mod.createdGroup(authmod.WithHopsBelow(ctx, 1), role(app, id)) {
		t.Error("the creator passes as the issuer of a contract")
	}
	if mod.createdGroup(ctx, role(app, otherID)) || mod.createdGroup(ctx, role(app, nil)) || mod.createdGroup(ctx, role(host, id)) {
		t.Error("passes another group, no group or another app")
	}
}

// TestSignGroupMemberSignsOnlyTheAskedContract: the host signs, as its app, the proposal of a swarm manager that makes
// the app a member of the group it asked to join, once. It signs no other proposal that names the request.
func TestSignGroupMemberSignsOnlyTheAskedContract(t *testing.T) {
	manager, member, app, gone := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	groupID, otherID := entryID(t, groupBy(member, app, "Home", 1)), entryID(t, groupBy(member, app, "Work", 1))
	req := &apphost.SignedAppGroupJoinRequest{AppGroupJoinRequest: apphost.NewAppGroupJoinRequest(app, groupID), FiledBySig: fakeSig}

	for name, tc := range map[string]struct {
		edit             func(c *authapi.Contract)
		expelled, noKeys bool
		want             int
		proposer         *astral.Identity
	}{
		"as asked":          {func(*authapi.Contract) {}, false, false, 1, manager},
		"for another group": {func(c *authapi.Contract) { c.Clauses[0] = clauseOf(t, otherID) }, false, false, 0, manager},
		"with one more": {func(c *authapi.Contract) {
			c.Clauses = append(c.Clauses, &authapi.Clause{Type: astral.String8(readObjectType)})
		}, false, false, 0, manager},
		"for no group":        {func(c *authapi.Contract) { c.Clauses[0].Constraints = nil }, false, false, 0, manager},
		"with no clause":      {func(c *authapi.Contract) { c.Clauses = nil }, false, false, 0, manager},
		"to another app":      {func(c *authapi.Contract) { c.Subject = member }, false, false, 0, manager},
		"from a plain member": {func(c *authapi.Contract) { c.Issuer = member }, false, false, 0, manager},
		"from an expelled":    {func(*authapi.Contract) {}, true, false, 0, manager},
		"by an expelled":      {func(*authapi.Contract) {}, false, false, 0, gone},
		"by a plain member":   {func(*authapi.Contract) {}, false, false, 1, member},
		"of an app elsewhere": {func(*authapi.Contract) {}, false, true, 0, manager},
		"for another request": {func(c *authapi.Contract) { c.RequestID = groupID }, false, false, 0, manager},
	} {
		t.Run(name, func(t *testing.T) {
			c := &authapi.Contract{Issuer: manager, Subject: app, Clauses: []*authapi.Clause{clauseOf(t, groupID)}, RequestID: entryID(t, req)}
			tc.edit(c)
			v := &answerView{expelled: []*astral.Identity{gone}, entries: []astral.Object{req, &userapi.SignedContractProposal{
				ContractProposal: &userapi.ContractProposal{Contract: c, ProposedBy: tc.proposer}, ProposedBySig: fakeSig,
			}}}
			if tc.expelled {
				v.expelled = []*astral.Identity{manager}
			}
			keys := linkKeys{held: []*astral.Identity{app}}
			if tc.noKeys {
				keys.held = nil
			}
			mod := &Module{Deps: Deps{Auth: managersAuth{managers: []*astral.Identity{manager}}, Crypto: signingKeys{keys}}}

			for _, want := range []int{tc.want, 0} {
				out, err := usermod.ReactOn(mod.signGroupMember).React(astral.NewContext(nil), v)
				if err != nil || len(out) != want {
					t.Fatalf("signed %v, %v; want %d signatures", out, err, want)
				}
				for _, obj := range out {
					if s, ok := obj.(*userapi.ContractSignature); !ok || !s.Signer.IsEqual(app) {
						t.Fatalf("wrote %v; want the signature of the app", obj)
					}
				}
				v.entries = append(v.entries, out...)
			}
		})
	}
}
