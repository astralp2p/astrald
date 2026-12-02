package objects

import (
	"regexp"
	"testing"

	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/fmt"
)

// note: viewsANSI strips lipgloss color escapes so assertions compare rendered text alone.
var viewsANSI = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func viewsPlain(s string) string {
	return viewsANSI.ReplaceAllString(s, "")
}

func TestDescriptorView_Render(t *testing.T) {
	view := DescriptorView{Descriptor: &objects.Descriptor{Data: astral.NewString8("hello")}}

	if got, want := viewsPlain(view.Render()), "➤ hello"; got != want {
		t.Errorf("Render(): got %q, want %q", got, want)
	}
}

func TestDescriptorView_InitRegistersView(t *testing.T) {
	got := viewsPlain(fmt.Sprintf("%v", &objects.Descriptor{Data: astral.NewString8("x")}))

	if want := "➤ x"; got != want {
		t.Errorf("Sprintf(%%v, descriptor): got %q, want %q", got, want)
	}
}

func TestRepositoryInfoView_RenderLeaf(t *testing.T) {
	view := RepositoryInfoView{RepositoryInfo: &objects.RepositoryInfo{
		Name:  "main",
		Label: "Main",
		Free:  2048,
		Kind:  objects.RepositoryKindRepository,
	}}

	if got, want := viewsPlain(view.Render()), "main: Main (2.0KiB free)"; got != want {
		t.Errorf("Render(): got %q, want %q", got, want)
	}
}

func TestRepositoryInfoView_RenderGroup(t *testing.T) {
	view := RepositoryInfoView{RepositoryInfo: &objects.RepositoryInfo{
		Name:       "local",
		Label:      "Local",
		Kind:       objects.RepositoryKindGroup,
		Children:   []astral.String8{"a", "b"},
		Concurrent: true,
	}}

	want := "local: Local (0B free) group [a, b] concurrent: true"
	if got := viewsPlain(view.Render()); got != want {
		t.Errorf("Render(): got %q, want %q", got, want)
	}
}

func TestRepositoryInfoView_InitRegistersView(t *testing.T) {
	got := viewsPlain(fmt.Sprintf("%v", &objects.RepositoryInfo{Name: "x"}))

	if want := "x:  (0B free)"; got != want {
		t.Errorf("Sprintf(%%v, repository info): got %q, want %q", got, want)
	}
}
