package objects

import (
	"regexp"
	"testing"

	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/fmt"
	"github.com/astralp2p/astrald/mod/log/views"
)

// note: viewsANSI strips lipgloss color escapes so assertions compare rendered text alone.
var viewsANSI = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func viewsStripANSI(s string) string {
	return viewsANSI.ReplaceAllString(s, "")
}

// why: size and bool text belong to mod/log/views, so expectations take it from there.
func viewsRenderSize(free uint64) string {
	size := astral.Size(free)
	return viewsStripANSI(views.SizeView{Size: &size}.Render())
}

func viewsRenderBool(b bool) string {
	value := astral.Bool(b)
	return viewsStripANSI(views.BoolView{Bool: &value}.Render())
}

func TestDescriptorView_Render(t *testing.T) {
	view := DescriptorView{Descriptor: &objects.Descriptor{Data: astral.NewString8("hello")}}

	if got, want := viewsStripANSI(view.Render()), "➤ hello"; got != want {
		t.Errorf("Render(): got %q, want %q", got, want)
	}
}

func TestDescriptorView_InitRegistersView(t *testing.T) {
	got := viewsStripANSI(fmt.Sprintf("%v", &objects.Descriptor{Data: astral.NewString8("x")}))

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

	want := "main: Main (" + viewsRenderSize(2048) + " free)"
	if got := viewsStripANSI(view.Render()); got != want {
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

	want := "local: Local (" + viewsRenderSize(0) + " free) group [a, b] concurrent: " + viewsRenderBool(true)
	if got := viewsStripANSI(view.Render()); got != want {
		t.Errorf("Render(): got %q, want %q", got, want)
	}
}

func TestRepositoryInfoView_InitRegistersView(t *testing.T) {
	got := viewsStripANSI(fmt.Sprintf("%v", &objects.RepositoryInfo{Name: "x"}))

	if want := "x:  (" + viewsRenderSize(0) + " free)"; got != want {
		t.Errorf("Sprintf(%%v, repository info): got %q, want %q", got, want)
	}
}
