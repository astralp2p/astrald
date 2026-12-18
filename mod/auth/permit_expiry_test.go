package auth

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// filedAt is a ContractRequest filed at t.
func filedAt(t time.Time) *user.ContractRequest {
	return &user.ContractRequest{FiledAt: astral.Time(t)}
}

// TestChildLinkExpiryNeverExceedsParent: the host → app link takes its expiry
// from the Privileged node → host link, which takes its own from the
// Privileged node's membership, so expiry(host → app) <= expiry(Privileged →
// host) <= the membership's expiry, whatever the membership's expiry is.
func TestChildLinkExpiryNeverExceedsParent(t *testing.T) {
	filed := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	req := filedAt(filed)
	full := filed.Add(PermitValidity)

	for _, c := range []struct {
		name       string
		membership astral.Time
		want       time.Time
	}{
		{"the user key issues, no membership", astral.Time{}, full},
		{"the membership outlives the validity", astral.Time(full.Add(time.Hour)), full},
		{"the membership expires first", astral.Time(filed.Add(time.Hour)), filed.Add(time.Hour)},
	} {
		parent := PermitExpiry(req, PermitValidity, c.membership)
		child := PermitExpiry(req, PermitValidity, parent)
		if !parent.Time().Equal(c.want) {
			t.Errorf("%v: Privileged → host link expires %v; want %v", c.name, parent.Time(), c.want)
		}
		if child.Time().After(parent.Time()) {
			t.Errorf("%v: host → app link expires %v, after its parent %v", c.name, child.Time(), parent.Time())
		}
		if m := c.membership.Time(); !m.IsZero() && parent.Time().After(m) {
			t.Errorf("%v: Privileged → host link expires %v, after the membership %v", c.name, parent.Time(), m)
		}
	}

	if got := PermitExpiry(nil, PermitValidity, astral.Time{}); !got.Time().IsZero() {
		t.Errorf("no request: expiry %v; want the zero time", got.Time())
	}
}

// TestShorterParentCutsChild: a parent link that expires before the request's
// validity ends cuts the child link to the parent's expiry.
func TestShorterParentCutsChild(t *testing.T) {
	filed := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	parent := astral.Time(filed.Add(30 * 24 * time.Hour))

	child := PermitExpiry(filedAt(filed), PermitValidity, parent)
	if !child.Time().Equal(parent.Time()) {
		t.Fatalf("host → app link expires %v; want its parent's %v", child.Time(), parent.Time())
	}
}
