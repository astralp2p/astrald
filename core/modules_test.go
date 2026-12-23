package core

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
)

type modA struct{}

func (*modA) Run(*astral.Context) error { return nil }

type modB struct{}

func (*modB) Run(*astral.Context) error { return nil }

type loaderFunc func(astral.Node, assets.Assets, *log.Logger) (Module, error)

func (f loaderFunc) Load(node astral.Node, a assets.Assets, l *log.Logger) (Module, error) {
	return f(node, a, l)
}

func newModulesNode() (*Node, *modA, *modB) {
	a, b := &modA{}, &modB{}
	node := &Node{modules: &Modules{loaded: map[string]Module{"a": a, "custom": b}}}
	return node, a, b
}

func TestInjectSetsExportedFields(t *testing.T) {
	node, a, b := newModulesNode()
	var deps struct {
		A      *modA
		B      *modB `mod:"custom"`
		hidden *modA
	}

	if err := Inject(node, &deps); err != nil {
		t.Fatalf("Inject: %v", err)
	}
	if deps.A != a {
		t.Errorf("A = %p, want module a %p", deps.A, a)
	}
	if deps.B != b {
		t.Errorf("B = %p, want module custom %p", deps.B, b)
	}
	if deps.hidden != nil {
		t.Errorf("unexported hidden = %p, want nil", deps.hidden)
	}
}

func TestInjectErrors(t *testing.T) {
	node, _, _ := newModulesNode()

	var wrongType struct{ A *modB }
	var missing struct{ Zzz Module }
	var value struct{ A *modA }

	tests := []struct {
		name   string
		node   astral.Node
		target any
		want   string
	}{
		{name: "wrong field type", node: node, target: &wrongType, want: "cannot inject field A"},
		{name: "missing module", node: node, target: &missing, want: "cannot find module zzz"},
		{name: "struct value", node: node, target: value, want: "expected a pointer to a struct"},
		{name: "nil node", node: nil, target: &value, want: "unsupported node type"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Inject(tt.node, tt.target)
			if err == nil || err.Error() != tt.want {
				t.Fatalf("Inject error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestLoad(t *testing.T) {
	node, a, _ := newModulesNode()

	got, err := Load[*modA](node, "a")
	if err != nil || got != a {
		t.Fatalf("Load[*modA](a) = (%p, %v), want (%p, nil)", got, err, a)
	}

	_, err = Load[*modB](node, "a")
	var unavailable ErrModuleUnavailable
	if !errors.As(err, &unavailable) || unavailable.Name != "a" {
		t.Fatalf("Load[*modB](a) error = %#v, want ErrModuleUnavailable{Name: a}", err)
	}
	if want := "module a unavailable"; err.Error() != want {
		t.Fatalf("Load[*modB](a) error = %q, want %q", err, want)
	}

	_, err = Load[*modB](nil, "a")
	if want := "unsupported node type"; err == nil || err.Error() != want {
		t.Fatalf("Load[*modB](nil node) error = %v, want %q", err, want)
	}
}

func TestEachLoadedModuleStopsOnError(t *testing.T) {
	node, _, _ := newModulesNode()
	errX := errors.New("x")

	calls := 0
	err := EachLoadedModule(node, func(Module) error {
		calls++
		return errX
	})

	if !errors.Is(err, errX) {
		t.Fatalf("EachLoadedModule error = %v, want %v", err, errX)
	}
	if calls != 1 {
		t.Fatalf("fn called %d times, want 1", calls)
	}
}

func TestRegisterModuleRejectsDuplicate(t *testing.T) {
	const name = "core-test-register-module"
	loader := loaderFunc(func(astral.Node, assets.Assets, *log.Logger) (Module, error) {
		return &modA{}, nil
	})
	if _, found := modules.Get(name); found {
		t.Fatalf("module %q is already registered", name)
	}
	t.Cleanup(func() { modules.Delete(name) })

	if err := RegisterModule(name, loader); err != nil {
		t.Fatalf("first RegisterModule: %v", err)
	}
	err := RegisterModule(name, loader)
	if want := "module already added"; err == nil || err.Error() != want {
		t.Fatalf("second RegisterModule error = %v, want %q", err, want)
	}
}

type closerMod struct{ closed bool }

func (*closerMod) Run(*astral.Context) error { return nil }
func (c *closerMod) Close() error            { c.closed = true; return nil }

// TestLoadErrorClosesLoadedModules: a load error stops startup and closes the
// modules that did load, so a node started again in the same process finds
// their resources free.
func TestLoadErrorClosesLoadedModules(t *testing.T) {
	held := &closerMod{}
	// why: the registry is process-wide, so a repeated run would otherwise find the names taken.
	t.Cleanup(func() {
		modules.Delete("test-close-held")
		modules.Delete("test-close-failing")
	})
	if err := RegisterModule("test-close-held", loaderFunc(func(astral.Node, assets.Assets, *log.Logger) (Module, error) {
		return held, nil
	})); err != nil {
		t.Fatal(err)
	}
	if err := RegisterModule("test-close-failing", loaderFunc(func(astral.Node, assets.Assets, *log.Logger) (Module, error) {
		return nil, errors.New("bad config")
	})); err != nil {
		t.Fatal(err)
	}

	m, _ := NewModules(nil, []string{"test-close-held", "test-close-failing"}, nil, log.New(nil))
	if _, err := m.loadEnabled(); err == nil {
		t.Fatal("loadEnabled: no error")
	}
	if !held.closed {
		t.Fatal("the loaded module was not closed")
	}
}

// modulesTrace records the lifecycle stages fake modules reach, in order.
// note: stages run in worker goroutines, so the trace is guarded.
type modulesTrace struct {
	mu     sync.Mutex
	events []string
}

func (tr *modulesTrace) add(event string) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.events = append(tr.events, event)
}

func (tr *modulesTrace) has(event string) bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return slices.Contains(tr.events, event)
}

// of returns the events whose module is name, in recorded order.
func (tr *modulesTrace) of(name string) []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	var out []string
	for _, e := range tr.events {
		if strings.HasPrefix(e, name+" ") {
			out = append(out, e)
		}
	}
	return out
}

// modulesRunMod implements only Module.
type modulesRunMod struct {
	name   string
	trace  *modulesTrace
	runErr error
}

func (m *modulesRunMod) Run(*astral.Context) error {
	m.trace.add(m.name + " run")
	return m.runErr
}

// modulesStageMod implements Module, DependencyLoader and Preparer.
type modulesStageMod struct {
	modulesRunMod
	prepareErr error
}

func (m *modulesStageMod) LoadDependencies(*astral.Context) error {
	m.trace.add(m.name + " deps")
	return nil
}

func (m *modulesStageMod) Prepare(context.Context) error {
	m.trace.add(m.name + " prepare")
	return m.prepareErr
}

// modulesRouterMod is a loaded module that routes queries and preprocesses them.
type modulesRouterMod struct {
	routed       atomic.Int32
	preprocessed atomic.Int32
}

func (*modulesRouterMod) Run(*astral.Context) error { return nil }
func (*modulesRouterMod) RoutingPriority() int      { return 7 }

func (m *modulesRouterMod) RouteQuery(*astral.Context, *astral.InFlightQuery, io.WriteCloser) (io.WriteCloser, error) {
	m.routed.Add(1)
	return &closeCounter{}, nil
}

func (m *modulesRouterMod) PreprocessQuery(*QueryModifier) error {
	m.preprocessed.Add(1)
	return nil
}

// modulesFailingCloser fails every Close and counts the calls.
type modulesFailingCloser struct {
	modulesRunMod
	closes atomic.Int32
}

func (c *modulesFailingCloser) Close() error {
	c.closes.Add(1)
	return errors.New("close failed")
}

// modulesRegister registers a loader that returns mod under name for the test's lifetime.
func modulesRegister(t *testing.T, name string, mod Module) {
	t.Helper()
	modulesRegisterLoader(t, name, loaderFunc(func(astral.Node, assets.Assets, *log.Logger) (Module, error) {
		return mod, nil
	}))
}

func modulesRegisterLoader(t *testing.T, name string, loader ModuleLoader) {
	t.Helper()
	if err := RegisterModule(name, loader); err != nil {
		t.Fatalf("RegisterModule(%q): %v", name, err)
	}
	t.Cleanup(func() { modules.Delete(name) })
}

func modulesQuietLogger() *log.Logger {
	l := log.New(nil)
	l.SetFilter(func(*log.Entry) bool { return false })
	return l
}

// modulesLogRecorder records the text of every entry a root logger emits.
// note: modules log from worker goroutines, so the lines are guarded.
type modulesLogRecorder struct {
	mu    sync.Mutex
	lines []string
}

func (r *modulesLogRecorder) LogEntry(e *log.Entry) {
	var parts []string
	for _, o := range e.Objects {
		parts = append(parts, astral.Stringify(o))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, strings.Join(parts, ""))
}

// matching returns the recorded lines that contain every one of subs.
func (r *modulesLogRecorder) matching(subs ...string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, line := range r.lines {
		if !slices.ContainsFunc(subs, func(s string) bool { return !strings.Contains(line, s) }) {
			out = append(out, line)
		}
	}
	return out
}

// modulesRecordingLogger returns a quiet logger whose entries rec records.
func modulesRecordingLogger(rec *modulesLogRecorder) *log.Logger {
	l := modulesQuietLogger()
	l.AddLogger(rec)
	return l
}

// modulesRunWithin runs m and fails the test when Run does not return in time.
// why a short context: a Run that waited for the context would show as a
// 2 s test instead of hiding in a long timeout.
func modulesRunWithin(t *testing.T, m *Modules) error {
	t.Helper()
	ctx, cancel := astral.NewContext(context.Background()).WithTimeout(2 * time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- m.Run(ctx) }()

	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("Modules.Run did not return")
		return nil
	}
}

func TestModulesRunLoadErrorRunsNoModule(t *testing.T) {
	const ok, missing = "core-test-modules-load-ok", "core-test-modules-load-missing"
	trace := &modulesTrace{}
	modulesRegister(t, ok, &modulesRunMod{name: ok, trace: trace})

	m, _ := NewModules(nil, []string{ok, missing}, nil, modulesQuietLogger())
	err := modulesRunWithin(t, m)

	if want := "load " + missing + ": module not found"; err == nil || err.Error() != want {
		t.Fatalf("Modules.Run error = %v, want %q", err, want)
	}
	if trace.has(ok + " run") {
		t.Fatal("a module ran after a load error")
	}
}

func TestModulesRunRunsEveryModule(t *testing.T) {
	const a, b = "core-test-modules-run-a", "core-test-modules-run-b"
	trace := &modulesTrace{}
	modulesRegister(t, a, &modulesRunMod{name: a, trace: trace})
	modulesRegister(t, b, &modulesRunMod{name: b, trace: trace})

	m, _ := NewModules(nil, []string{a, b}, nil, modulesQuietLogger())
	if err := modulesRunWithin(t, m); err != nil {
		t.Fatalf("Modules.Run error = %v, want nil", err)
	}

	for _, name := range []string{a, b} {
		if !trace.has(name + " run") {
			t.Errorf("module %v did not run", name)
		}
	}
}

func TestModulesRunStagesInOrder(t *testing.T) {
	const name = "core-test-modules-stages"
	trace := &modulesTrace{}
	modulesRegister(t, name, &modulesStageMod{modulesRunMod: modulesRunMod{name: name, trace: trace}})

	m, _ := NewModules(nil, []string{name}, nil, modulesQuietLogger())
	if err := modulesRunWithin(t, m); err != nil {
		t.Fatalf("Modules.Run error = %v, want nil", err)
	}

	want := []string{name + " deps", name + " prepare", name + " run"}
	if got := trace.of(name); !slices.Equal(got, want) {
		t.Fatalf("stages = %q, want %q", got, want)
	}
}

func TestModulesRunPrepareErrorSkipsOnlyThatModule(t *testing.T) {
	const failing, sibling = "core-test-modules-prepare-failing", "core-test-modules-prepare-sibling"
	trace := &modulesTrace{}
	modulesRegister(t, failing, &modulesStageMod{
		modulesRunMod: modulesRunMod{name: failing, trace: trace},
		prepareErr:    errors.New("x"),
	})
	modulesRegister(t, sibling, &modulesStageMod{modulesRunMod: modulesRunMod{name: sibling, trace: trace}})

	m, _ := NewModules(nil, []string{failing, sibling}, nil, modulesQuietLogger())
	if err := modulesRunWithin(t, m); err != nil {
		t.Fatalf("Modules.Run error = %v, want nil", err)
	}

	if !trace.has(failing + " prepare") {
		t.Fatal("the failing module was not prepared")
	}
	if trace.has(failing + " run") {
		t.Error("a module whose Prepare failed ran")
	}
	if !trace.has(sibling + " run") {
		t.Error("the sibling module did not run")
	}
}

func TestModulesRunIgnoresModuleRunErrors(t *testing.T) {
	const failing, canceled = "core-test-modules-run-failing", "core-test-modules-run-canceled"
	trace := &modulesTrace{}
	modulesRegister(t, failing, &modulesRunMod{name: failing, trace: trace, runErr: errors.New("x")})
	modulesRegister(t, canceled, &modulesRunMod{name: canceled, trace: trace, runErr: context.Canceled})
	rec := &modulesLogRecorder{}

	m, _ := NewModules(nil, []string{failing, canceled}, nil, modulesRecordingLogger(rec))
	if err := modulesRunWithin(t, m); err != nil {
		t.Fatalf("Modules.Run error = %v, want nil", err)
	}

	for _, name := range []string{failing, canceled} {
		if !trace.has(name + " run") {
			t.Errorf("module %v did not run", name)
		}
	}
	if got := rec.matching("ended with error", failing); len(got) != 1 {
		t.Errorf("entries reporting the failing module = %q, want 1", got)
	}
	if got := rec.matching("ended with error", canceled); len(got) != 0 {
		t.Errorf("entries reporting the canceled module = %q, want none", got)
	}
}

func TestModulesRunAddsLoadedRoutersToTheNode(t *testing.T) {
	const name = "core-test-modules-router"
	node, err := NewNode(astral.GenerateIdentity(), nil)
	if err != nil {
		t.Fatalf("NewNode: %v", err)
	}
	node.log.SetFilter(func(*log.Entry) bool { return false })

	mod := &modulesRouterMod{}
	modulesRegister(t, name, mod)

	m, _ := NewModules(node, []string{name}, node.assets, modulesQuietLogger())
	if err := modulesRunWithin(t, m); err != nil {
		t.Fatalf("Modules.Run error = %v, want nil", err)
	}

	q := astral.Launch(astral.NewQuery(nil, nil, "core-test"))
	if _, err := node.RouteQuery(astral.NewContext(context.Background()), q, &closeCounter{}); err != nil {
		t.Fatalf("RouteQuery error = %v, want nil", err)
	}
	if n := mod.routed.Load(); n != 1 {
		t.Errorf("module routed %d queries, want 1", n)
	}
	if n := mod.preprocessed.Load(); n != 1 {
		t.Errorf("module preprocessed %d queries, want 1", n)
	}
}

func TestModulesRunClosesLoadedModuleWhoseCloseFails(t *testing.T) {
	const held, failing = "core-test-modules-close-held", "core-test-modules-close-failing"
	trace := &modulesTrace{}
	closer := &modulesFailingCloser{modulesRunMod: modulesRunMod{name: held, trace: trace}}
	modulesRegister(t, held, closer)
	modulesRegisterLoader(t, failing, loaderFunc(func(astral.Node, assets.Assets, *log.Logger) (Module, error) {
		return nil, errors.New("bad config")
	}))
	rec := &modulesLogRecorder{}

	m, _ := NewModules(nil, []string{held, failing}, nil, modulesRecordingLogger(rec))
	err := modulesRunWithin(t, m)

	if want := "load " + failing + ": bad config"; err == nil || err.Error() != want {
		t.Fatalf("Modules.Run error = %v, want %q", err, want)
	}
	if n := closer.closes.Load(); n != 1 {
		t.Errorf("Close called %d times, want 1", n)
	}
	if trace.has(held + " run") {
		t.Error("the loaded module ran after a load error")
	}
	if got := rec.matching("module "+held+" close", "close failed"); len(got) != 1 {
		t.Errorf("entries reporting the failed close = %q, want 1", got)
	}
}
