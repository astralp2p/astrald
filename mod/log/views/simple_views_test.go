package views

import (
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/fmt"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/astral/log/theme"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

type simpleViewsText string

func (v simpleViewsText) Render() string { return string(v) }

// note: the cleanup restores the astral.Stringify rendering T has with no builder registered.
// note: fmt keeps no way to unregister a builder, so this restores the rendering,
// not the absence of the builder; fmt.HasView reports true afterwards.
func simpleViewsRestoreStringify[T astral.Object](t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		fmt.SetView(func(o T) fmt.View {
			return simpleViewsText(astral.Stringify(o))
		})
	})
}

// note: the default test profile is Ascii, which renders every style as plain text.
// why: TrueColor makes the style a view picks observable in the raw output.
func simpleViewsForceTrueColor(t *testing.T) {
	t.Helper()
	prev := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
	lipgloss.SetColorProfile(termenv.TrueColor)
}

func TestAckViewRender(t *testing.T) {
	if got, want := ansi.ReplaceAllString(AckView{}.Render(), ""), "(ack)"; got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}

func TestAckViewRegistered(t *testing.T) {
	if _, ok := fmt.ViewFor(&astral.Ack{}).(*AckView); !ok {
		t.Fatalf("ViewFor(*astral.Ack) = %T, want *AckView", fmt.ViewFor(&astral.Ack{}))
	}
}

func TestBoolViewRender(t *testing.T) {
	simpleViewsForceTrueColor(t)

	for _, c := range []struct {
		in   bool
		want string
	}{
		{true, theme.True.Render("true")},
		{false, theme.False.Render("false")},
	} {
		if got := (BoolView{Bool: astral.NewBool(c.in)}).Render(); got != c.want {
			t.Errorf("Render(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestBoolViewRegistered(t *testing.T) {
	b := astral.NewBool(true)

	v, ok := fmt.ViewFor(b).(*BoolView)
	if !ok {
		t.Fatalf("ViewFor(*astral.Bool) = %T, want *BoolView", fmt.ViewFor(b))
	}
	if v.Bool != b {
		t.Fatalf("view wraps %p, want %p", v.Bool, b)
	}
}

func TestEOSViewRender(t *testing.T) {
	if got, want := ansi.ReplaceAllString(EOSView{}.Render(), ""), "(end of stream)"; got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}

func TestEOSViewRegistered(t *testing.T) {
	if _, ok := fmt.ViewFor(&astral.EOS{}).(*EOSView); !ok {
		t.Fatalf("ViewFor(*astral.EOS) = %T, want *EOSView", fmt.ViewFor(&astral.EOS{}))
	}
}

func TestErrorViewRender(t *testing.T) {
	if got, want := ansi.ReplaceAllString(ErrorView{Error: astral.NewError("boom")}.Render(), ""), "boom"; got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}

func TestErrorViewRegistered(t *testing.T) {
	v := fmt.ViewFor(astral.NewError("x"))

	if _, ok := v.(ErrorView); !ok {
		t.Fatalf("ViewFor(*astral.ErrorMessage) = %T, want ErrorView", v)
	}
	if got, want := ansi.ReplaceAllString(v.Render(), ""), "x"; got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}

func TestNilViewRender(t *testing.T) {
	if got, want := ansi.ReplaceAllString(NilView{}.Render(), ""), "(nil)"; got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}

func TestNilViewRegistered(t *testing.T) {
	if _, ok := fmt.ViewFor(&astral.Nil{}).(*NilView); !ok {
		t.Fatalf("ViewFor(*astral.Nil) = %T, want *NilView", fmt.ViewFor(&astral.Nil{}))
	}
}

func TestNonceViewRender(t *testing.T) {
	n := astral.Nonce(0x0123456789abcdef)

	if got, want := ansi.ReplaceAllString(NonceView{Nonce: &n}.Render(), ""), "0123456789abcdef"; got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}

func TestNonceViewRegistered(t *testing.T) {
	n := astral.Nonce(42)

	if v, ok := fmt.ViewFor(&n).(*NonceView); !ok || v.Nonce != &n {
		t.Fatalf("ViewFor(*astral.Nonce) = %#v, want *NonceView wrapping the nonce", fmt.ViewFor(&n))
	}
}

func TestSizeViewRender(t *testing.T) {
	simpleViewsForceTrueColor(t)

	for _, c := range []struct {
		name string
		in   astral.Size
		num  string
		unit string
	}{
		{"bytes", 512, "512", "B"},
		{"binary unit", 1536, "1.5", "KiB"},
		// why: "0B" is the shortest rendering; the unit check reads its first byte.
		{"zero", 0, "0", "B"},
		// note: this case pins the astral-go HumanReadableBinary threshold (KiB only above 1024),
		// so a failure here can come from an astral-go change, not from SizeView.
		{"one KiB stays in bytes", 1024, "1024", "B"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := c.in
			got := SizeView{Size: &s}.Render()

			if text, want := ansi.ReplaceAllString(got, ""), c.num+c.unit; text != want {
				t.Fatalf("Render(%d) text = %q, want %q", uint64(c.in), text, want)
			}
			if want := theme.Size.Render(c.num) + theme.Size.Bri(theme.Least).Render(c.unit); got != want {
				t.Fatalf("Render(%d) = %q, want number %q and unit %q styled apart: %q", uint64(c.in), got, c.num, c.unit, want)
			}
		})
	}
}

func TestSizeViewRegistered(t *testing.T) {
	s := astral.Size(1)

	if v, ok := fmt.ViewFor(&s).(*SizeView); !ok || v.Size != &s {
		t.Fatalf("ViewFor(*astral.Size) = %#v, want *SizeView wrapping the size", fmt.ViewFor(&s))
	}
}

func TestTagViewRender(t *testing.T) {
	tag := log.Tag("net")

	if got, want := ansi.ReplaceAllString(TagView{Tag: &tag}.Render(), ""), "[net] "; got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}

func TestTagViewRegistered(t *testing.T) {
	tag := log.Tag("net")

	if v, ok := fmt.ViewFor(&tag).(*TagView); !ok || v.Tag != &tag {
		t.Fatalf("ViewFor(*log.Tag) = %#v, want *TagView wrapping the tag", fmt.ViewFor(&tag))
	}
}

func TestRuntimeArrayViewRender(t *testing.T) {
	t.Run("two elements", func(t *testing.T) {
		arr, err := astral.NewRuntimeArray("uint8", 2)
		if err != nil {
			t.Fatal(err)
		}
		for i, v := range []uint8{1, 2} {
			if err := arr.Set(i, astral.NewUint8(v)); err != nil {
				t.Fatal(err)
			}
		}

		if got, want := ansi.ReplaceAllString(RuntimeArrayView{RuntimeArray: arr}.Render(), ""), "[2]{1, 2}"; got != want {
			t.Fatalf("Render() = %q, want %q", got, want)
		}
	})

	t.Run("zero length", func(t *testing.T) {
		arr, err := astral.NewRuntimeArray("uint8", 0)
		if err != nil {
			t.Fatal(err)
		}

		if got, want := ansi.ReplaceAllString(RuntimeArrayView{RuntimeArray: arr}.Render(), ""), "[0]{}"; got != want {
			t.Fatalf("Render() = %q, want %q", got, want)
		}
	})
}

func TestRuntimeArrayViewRegistered(t *testing.T) {
	arr, err := astral.NewRuntimeArray("uint8", 1)
	if err != nil {
		t.Fatal(err)
	}

	if v, ok := fmt.ViewFor(arr).(RuntimeArrayView); !ok || v.RuntimeArray != arr {
		t.Fatalf("ViewFor(*astral.RuntimeArray) = %#v, want RuntimeArrayView wrapping the array", fmt.ViewFor(arr))
	}
}

func TestQueryViewRender(t *testing.T) {
	caller, target := astral.GenerateIdentity(), astral.GenerateIdentity()
	q := &astral.Query{
		Nonce:       astral.Nonce(0xabc),
		Caller:      caller,
		Target:      target,
		QueryString: "x.y?b=1&a=2",
	}

	// note: caller and target render through whichever identity view is registered.
	want := "[0000000000000abc] " + render(caller) + " -> " + render(target) + ":x.y?a=2&b=1"

	if got := ansi.ReplaceAllString(QueryView{Query: q}.Render(), ""); got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}

func TestUseQueryView(t *testing.T) {
	simpleViewsRestoreStringify[*astral.Query](t)

	UseQueryView()

	q := astral.NewQuery(astral.GenerateIdentity(), astral.GenerateIdentity(), "x.y")
	v, ok := fmt.ViewFor(q).(QueryView)
	if !ok {
		t.Fatalf("ViewFor(*astral.Query) = %T, want QueryView", fmt.ViewFor(q))
	}
	if v.Query != q {
		t.Fatalf("view wraps %p, want %p", v.Query, q)
	}
}

func TestUseIdentityView(t *testing.T) {
	simpleViewsRestoreStringify[*astral.Identity](t)
	setIdentityResolver(t, nil)

	UseIdentityView()

	id := astral.GenerateIdentity()
	v, ok := fmt.ViewFor(id).(IdentityView)
	if !ok {
		t.Fatalf("ViewFor(*astral.Identity) = %T, want IdentityView", fmt.ViewFor(id))
	}
	if v.Highlight {
		t.Fatal("registered IdentityView has Highlight set, want false")
	}
	if v.Identity != id {
		t.Fatalf("view wraps %p, want %p", v.Identity, id)
	}
	if got, want := render(id), id.Fingerprint(); got != want {
		t.Fatalf("render = %q, want the fingerprint %q", got, want)
	}
}

func TestIdentityViewRenderHighlight(t *testing.T) {
	setIdentityResolver(t, nil)
	id := astral.GenerateIdentity()

	simpleViewsForceTrueColor(t)
	highlighted := IdentityView{Highlight: true, Identity: id}.Render()

	// note: Highlight changes only the style, so the text stays the fingerprint.
	if got, want := ansi.ReplaceAllString(highlighted, ""), id.Fingerprint(); got != want {
		t.Fatalf("Render() = %q, want the fingerprint %q", got, want)
	}
	if plain := (IdentityView{Identity: id}).Render(); highlighted == plain {
		t.Fatalf("highlighted Render() = %q, want a style different from the plain %q", highlighted, plain)
	}
}
