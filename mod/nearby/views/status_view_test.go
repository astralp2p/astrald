package nearby

import (
	"regexp"
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/api/nearby"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/fmt"
)

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func plain(s string) string { return ansiEscape.ReplaceAllString(s, "") }

func statusOf(t *testing.T, id *astral.Identity, objs ...astral.Object) *nearby.Status {
	t.Helper()
	bundle := astral.NewBundle()
	if err := bundle.Append(objs...); err != nil {
		t.Fatalf("Append: %v", err)
	}
	return &nearby.Status{Identity: id, Attachments: bundle}
}

// A status without attachments renders as its identity alone.
func TestStatusViewRendersTheIdentityAloneWithoutAttachments(t *testing.T) {
	id := astral.GenerateIdentity()

	got := StatusView{Status: statusOf(t, id)}.Render()

	if want := fmt.Sprint(id); got != want {
		t.Fatalf("Render() = %q; want %q", got, want)
	}
	if strings.Contains(got, "(") {
		t.Fatalf("Render() = %q; want no parentheses", got)
	}
}

// The attachments follow the identity in parentheses: alias, flags in order, then the
// count of the other objects.
func TestStatusViewRendersAliasFlagsAndOtherAttachments(t *testing.T) {
	id := astral.GenerateIdentity()
	s := statusOf(t, id,
		&nearby.PublicProfile{NodeID: id, NodeAlias: "alpha"},
		nearby.NewFlag("adoptable"),
		nearby.NewFlag("relay"),
		astral.NewString8("other"),
	)

	got := plain(StatusView{Status: s}.Render())

	want := plain(fmt.Sprint(id)) + " (alpha, adoptable, relay, 1 other attachment)"
	if got != want {
		t.Fatalf("Render() = %q; want %q", got, want)
	}
}

// A status with only a profile renders the alias in parentheses.
func TestStatusViewRendersAnAliasOnly(t *testing.T) {
	id := astral.GenerateIdentity()
	s := statusOf(t, id, &nearby.PublicProfile{NodeID: id, NodeAlias: "alpha"})

	got := StatusView{Status: s}.Render()

	if !strings.Contains(got, " (") || !strings.Contains(got, "alpha") || !strings.HasSuffix(got, ")") {
		t.Fatalf("Render() = %q; want the alias in parentheses at the end", got)
	}
}

// Objects of no known type collapse into one counted item.
func TestStatusViewAttachmentsCountsUnknownObjects(t *testing.T) {
	id := astral.GenerateIdentity()
	s := statusOf(t, id, astral.NewString8("a"), astral.NewString8("b"))

	list := StatusView{Status: s}.attachments()

	if len(list) != 1 {
		t.Fatalf("attachments() = %q; want 1 item", list)
	}
	if got := plain(list[0]); got != "2 other attachment" {
		t.Fatalf("attachments()[0] = %q; want %q", got, "2 other attachment")
	}
}

// The astral printer renders a *nearby.Status through StatusView.
func TestStatusIsPrintedThroughStatusView(t *testing.T) {
	id := astral.GenerateIdentity()
	s := statusOf(t, id, &nearby.PublicProfile{NodeID: id, NodeAlias: "alpha"})

	if got, want := fmt.Sprint(s), (StatusView{Status: s}).Render(); got != want {
		t.Fatalf("Sprint(status) = %q; want %q", got, want)
	}
}
