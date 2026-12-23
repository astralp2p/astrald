package aliasgen

import (
	"slices"
	"strings"
	"testing"
)

func TestNewReturnsAdjectiveNounFromLists(t *testing.T) {
	for i := 0; i < 200; i++ {
		name := New()

		adj, noun, ok := strings.Cut(name, "-")
		if !ok {
			t.Fatalf("New() = %q, want adjective-noun", name)
		}
		if !slices.Contains(adjectives, adj) {
			t.Fatalf("New() = %q: adjective %q not in adjectives", name, adj)
		}
		if !slices.Contains(nouns, noun) {
			t.Fatalf("New() = %q: noun %q not in nouns", name, noun)
		}
	}
}
