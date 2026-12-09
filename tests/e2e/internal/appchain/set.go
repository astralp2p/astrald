package appchain

import (
	"fmt"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	userclient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
)

// Set is the swarm state of one node: its entries by entry ID.
type Set map[string]astral.Object

// ReadSet reads every entry of the set of n, as n answers its swarm state ops
// to its own token.
func ReadSet(ctx *astral.Context, n provider.Node) (Set, error) {
	client := userclient.New(nil, n.Admin())
	ids, errp := client.FollowSwarmState(ctx, false)
	var listed []*astral.ObjectID
	for id := range ids {
		listed = append(listed, id)
	}
	if *errp != nil {
		return nil, fmt.Errorf("list the set of %v: %w", n.Identity, *errp)
	}

	set := make(Set, len(listed))
	err := client.ReadSwarmStateEntries(ctx, listed, func(entry astral.Object, _ error) {
		if entry == nil {
			return
		}
		if id, err := astral.ResolveObjectID(entry); err == nil {
			set[id.String()] = entry
		}
	})
	if err != nil {
		return nil, fmt.Errorf("read the entries of %v: %w", n.Identity, err)
	}
	return set, nil
}

// Chain names the parties of the request that gave App its permit: Approver
// answered it, Host filed it and signs the last link.
type Chain struct {
	RequestID           *astral.ObjectID
	Approver, Host, App *astral.Identity
}

// Problems lists what the set lacks of the chain c, or holds beyond it. An
// empty list is a set that holds the request, the Approval of the approver,
// and the host link and the app link of the request, signed by both parties
// and naming it. The host link passes SeeObjects one hop and the app link
// passes it at delegation 0, and the app link expires no later than the host
// link. No contract names the app but the one of its host.
func (s Set) Problems(c Chain) (problems []string) {
	req, _ := s[c.RequestID.String()].(*user.SignedContractRequest)
	if req.IsNil() || !req.FiledBy.IsEqual(c.Host) || !req.Identity.IsEqual(c.App) {
		problems = append(problems, fmt.Sprintf("holds no request %v that %v filed for %v", c.RequestID, c.Host, c.App))
	}
	if !s.approved(c) {
		problems = append(problems, fmt.Sprintf("holds no Approval of %v by %v", c.RequestID, c.Approver))
	}

	var hostLink, appLink *auth.SignedContract
	var hosts, apps int
	for _, sc := range contracts(s) {
		switch {
		case sc.Subject.IsEqual(c.App) && !sc.Issuer.IsEqual(c.Host):
			problems = append(problems, fmt.Sprintf("holds a contract %v → %v: the app has a contract from %v alone", sc.Issuer, sc.Subject, c.Host))
		case !named(sc, c.RequestID):
		case sc.Issuer.IsEqual(c.Approver) && sc.Subject.IsEqual(c.Host):
			hostLink, hosts = sc, hosts+1
		case sc.Issuer.IsEqual(c.Host) && sc.Subject.IsEqual(c.App):
			appLink, apps = sc, apps+1
		default:
			problems = append(problems, fmt.Sprintf("holds a contract %v → %v that names the request: want the host link and the app link alone", sc.Issuer, sc.Subject))
		}
	}
	if hosts != 1 || apps != 1 {
		return append(problems, fmt.Sprintf("holds %d host links and %d app links of the request; want one each", hosts, apps))
	}
	return append(problems, linkProblems(hostLink, appLink)...)
}

// approved reports whether the set holds an Approval of the request by the
// approver of c.
func (s Set) approved(c Chain) bool {
	for _, obj := range s {
		a, ok := obj.(*user.SignedApproval)
		if ok && !a.IsNil() && a.Issuer.IsEqual(c.Approver) && a.RequestID != nil && a.RequestID.IsEqual(c.RequestID) {
			return true
		}
	}
	return false
}

// contracts returns the signed contracts of the set.
func contracts(s Set) (list []*auth.SignedContract) {
	for _, obj := range s {
		if sc, ok := obj.(*auth.SignedContract); ok && !sc.IsNil() {
			list = append(list, sc)
		}
	}
	return list
}

// named reports whether sc names the request id.
func named(sc *auth.SignedContract, id *astral.ObjectID) bool {
	return sc.RequestID != nil && sc.RequestID.IsEqual(id)
}

// linkProblems lists what is wrong with the permits, the signatures and the
// expiry of a host link and its app link.
func linkProblems(hostLink, appLink *auth.SignedContract) (problems []string) {
	for name, want := range map[string]struct {
		link       *auth.SignedContract
		delegation astral.Uint8
	}{"host link": {hostLink, 1}, "app link": {appLink, 0}} {
		if len(want.link.Permits) != 1 || string(want.link.Permits[0].Action) != seeObjects || want.link.Permits[0].Delegation != want.delegation {
			problems = append(problems, fmt.Sprintf("the %v permits %v; want SeeObjects at delegation %d", name, want.link.Permits, want.delegation))
		}
		if want.link.IssuerSig == nil || want.link.SubjectSig == nil {
			problems = append(problems, fmt.Sprintf("the %v lacks a signature", name))
		}
	}
	if appLink.ExpiresAt.Time().After(hostLink.ExpiresAt.Time()) {
		problems = append(problems, fmt.Sprintf("the app link expires at %v, after the host link at %v", appLink.ExpiresAt, hostLink.ExpiresAt))
	}
	return problems
}
