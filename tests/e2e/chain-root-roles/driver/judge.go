package main

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/appchain"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
)

// judge waits for the set of node1 to hold what the plant brought, and then
// compares the two reads.
func judge(ctx *astral.Context, f *facts, node1, node2, leaf provider.Node, target *astral.Identity, bait *astral.ObjectID) error {
	deadline := time.Now().Add(2 * appchain.Within)
	var problems []string
	for {
		set, err := appchain.ReadSet(ctx, node1)
		if err != nil {
			return err
		}
		problems = setProblems(set, f, node2, leaf)
		if len(problems) == 0 {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the set of node1 lacks the planted links after %v:\n%s", 2*appchain.Within, strings.Join(problems, "\n"))
		}
		time.Sleep(time.Second)
	}

	// the trusted root's link: node1 serves node2 the bait. It is read first,
	// so that node1 holds the links of both roots, in its set and in its index,
	// when the plain root's link is judged.
	read := time.Now().Add(appchain.Within)
	for {
		data, err := readAs(ctx, node2, target, bait)
		if err == nil {
			if uint64(len(data)) != bait.Size || sha256.Sum256(data) != bait.Hash {
				return fmt.Errorf("node2 read %d bytes that are not the bait %v", len(data), bait)
			}
			break
		}
		if time.Now().After(read) {
			return fmt.Errorf("node2 read nothing of the bait through the link of the trusted root within %v: %w", appchain.Within, err)
		}
		time.Sleep(time.Second)
	}

	// the plain root's link: node1 refuses jp-leaf the bait. A failure that is
	// no refusal says nothing about the roots, so it is read again.
	refuse := time.Now().Add(appchain.Within)
	for {
		_, err := readAs(ctx, leaf, target, bait)
		switch {
		case err == nil:
			return fmt.Errorf("jp-leaf read the bait from node1 through the link of a root that holds the member role alone")
		case appchain.Refused(err):
			fmt.Println("oracle: node1 serves node2 its bait through a link whose root holds the trusted-member role, one hop up, and refuses jp-leaf through a link whose root holds the member role alone")
			return nil
		case time.Now().After(refuse):
			return fmt.Errorf("jp-leaf saw no refusal of the bait within %v: %w", appchain.Within, err)
		}
		time.Sleep(time.Second)
	}
}

// setProblems lists what the set of node1 lacks of the plant: the Membership
// of each root with its roles, and the link of each root to its host, with
// ReadObject at delegation 1, signed by both parties, naming the request the
// host filed.
func setProblems(set appchain.Set, f *facts, node2, leaf provider.Node) (problems []string) {
	roles := map[string][]string{}
	links := map[string][]*auth.SignedContract{}
	for _, obj := range set {
		sc, ok := obj.(*auth.SignedContract)
		if !ok || sc.IsNil() {
			continue
		}
		switch {
		case user.IsMembership(sc.Contract):
			for _, c := range sc.Clauses {
				roles[sc.Subject.String()] = append(roles[sc.Subject.String()], string(c.Type))
			}
		case sc.Issuer.String() == f.Trusted || sc.Issuer.String() == f.Plain:
			links[sc.Issuer.String()] = append(links[sc.Issuer.String()], sc)
		}
	}

	member, trusted := user.SwarmMemberRole{}.ObjectType(), user.SwarmTrustedMemberRole{}.ObjectType()
	for _, w := range []struct {
		name, root string
		want       []string
		host       provider.Node
		request    string
	}{
		{"trusted root", f.Trusted, []string{member, trusted}, node2, f.RequestNode2},
		{"plain root", f.Plain, []string{member}, leaf, f.RequestLeaf},
	} {
		if got := roles[w.root]; !sameSet(got, w.want) {
			problems = append(problems, fmt.Sprintf("the %v holds the roles %v in the set; want %v", w.name, got, w.want))
		}
		ls := links[w.root]
		if len(ls) != 1 {
			problems = append(problems, fmt.Sprintf("the set holds %d contracts of the %v; want its link to %v", len(ls), w.name, w.host.Identity))
			continue
		}
		l := ls[0]
		switch {
		case l.Subject.String() != w.host.Identity:
			problems = append(problems, fmt.Sprintf("the link of the %v runs to %v, not %v", w.name, l.Subject, w.host.Identity))
		case l.RequestID == nil || l.RequestID.String() != w.request:
			problems = append(problems, fmt.Sprintf("the link of the %v names request %v, not %v", w.name, l.RequestID, w.request))
		case len(l.Clauses) != 1 || string(l.Clauses[0].Type) != readObject || l.Clauses[0].Delegation != 1:
			problems = append(problems, fmt.Sprintf("the link of the %v carries %v; want ReadObject at delegation 1", w.name, l.Clauses))
		case l.IssuerSig == nil || l.SubjectSig == nil:
			problems = append(problems, fmt.Sprintf("the link of the %v lacks a signature", w.name))
		}
	}
	return problems
}

// sameSet reports whether a and b hold the same strings.
func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]bool{}
	for _, x := range a {
		seen[x] = true
	}
	for _, x := range b {
		if !seen[x] {
			return false
		}
	}
	return true
}
