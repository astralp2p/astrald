package nodes

import (
	"errors"
	"slices"
	"sync"
	"testing"

	dirapi "github.com/astralp2p/astral-go/api/dir"
	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	nodesapi "github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	dirmod "github.com/astralp2p/astrald/mod/dir"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
	"github.com/astralp2p/astrald/mod/scheduler"
)

// resolvingDir answers ResolveIdentity with a fixed identity or error and keeps
// the names it was asked about.
//
// why: the embedded nil interface satisfies dirmod.Module without implementing
// it. Any other method panics, which asserts the op reads nothing else from the
// directory.
type resolvingDir struct {
	dirmod.Module
	id  *astral.Identity
	err error

	mu    sync.Mutex
	asked []string
}

func (d *resolvingDir) ResolveIdentity(name string) (*astral.Identity, error) {
	d.mu.Lock()
	d.asked = append(d.asked, name)
	d.mu.Unlock()
	return d.id, d.err
}

func (d *resolvingDir) names() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.asked)
}

// settlingScheduler keeps every task it is given and finishes it at once.
// settle runs on the task before the finished handle is returned, so a test
// sets the task's result there. A non-nil err refuses the task instead.
//
// why: the embedded nil interface satisfies scheduler.Module; Schedule is the
// only method the ops call.
type settlingScheduler struct {
	scheduler.Module
	err    error
	settle func(scheduler.Task)

	mu    sync.Mutex
	tasks []scheduler.Task
}

func (s *settlingScheduler) Schedule(task scheduler.Task, _ ...scheduler.Done) (scheduler.ScheduledTask, error) {
	s.mu.Lock()
	s.tasks = append(s.tasks, task)
	s.mu.Unlock()

	if s.err != nil {
		return nil, s.err
	}
	if s.settle != nil {
		s.settle(task)
	}
	return finishedTask{}, nil
}

func (s *settlingScheduler) scheduled() []scheduler.Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.tasks)
}

// failingParseExonet refuses to parse every endpoint with err.
type failingParseExonet struct {
	stubExonet
	err error
}

func (e *failingParseExonet) Parse(string, string) (exonetapi.Endpoint, error) {
	return nil, e.err
}

// opNewLinkFactory is a strategy factory that is only listed, never built.
type opNewLinkFactory struct{}

func (opNewLinkFactory) Build(*astral.Identity) nodesmod.LinkStrategy { return nil }

// opNewLinkModule returns a module whose auth admits every caller and whose
// directory resolves every name to target.
func opNewLinkModule(target *astral.Identity, exo exonetmod.Module, sched scheduler.Module) *Module {
	mod := opLinksModule()
	mod.log = log.New(astral.GenerateIdentity())
	mod.Deps.Dir = &resolvingDir{id: target}
	mod.Deps.Exonet = exo
	mod.Deps.Scheduler = sched
	return mod
}

// requireRefusal fails unless the op answered exactly the error_message want.
func requireRefusal(t *testing.T, w *recordingWriter, want error) {
	t.Helper()
	if got := w.refusal(t); got != want.Error() {
		t.Fatalf("answered %q; want %q", got, want.Error())
	}
}

// TestOpNewLinkAnswersUnknownIdentity: a directory that cannot resolve the
// name answers ErrUnknownIdentity and schedules nothing.
func TestOpNewLinkAnswersUnknownIdentity(t *testing.T) {
	sched := &settlingScheduler{}
	mod := opNewLinkModule(nil, &stubExonet{}, sched)
	mod.Deps.Dir = &resolvingDir{err: errors.New("no such alias")}

	w := newRecordingWriter()
	if err := route(t, mod.OpNewLink, astral.GenerateIdentity(), "nodes.new_link?identity=ghost", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	requireRefusal(t, w, dirapi.ErrUnknownIdentity)
	if got := sched.scheduled(); len(got) != 0 {
		t.Fatalf("scheduled %v; want nothing", got)
	}
}

// TestOpNewLinkAnswersInvalidEndpointWithoutColon: an endpoint with no
// network separator answers ErrInvalidEndpoint and schedules nothing.
func TestOpNewLinkAnswersInvalidEndpointWithoutColon(t *testing.T) {
	sched := &settlingScheduler{}
	mod := opNewLinkModule(astral.GenerateIdentity(), &stubExonet{}, sched)

	w := newRecordingWriter()
	if err := route(t, mod.OpNewLink, astral.GenerateIdentity(), "nodes.new_link?identity=peer&endpoint=tcp", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	requireRefusal(t, w, exonetapi.ErrInvalidEndpoint)
	if got := sched.scheduled(); len(got) != 0 {
		t.Fatalf("scheduled %v; want nothing", got)
	}
}

// TestOpNewLinkAnswersParseFailures: a network the exonet module does not know
// answers ErrUnsupportedNetwork; any other parse failure answers
// ErrInvalidEndpoint. Neither schedules a task.
func TestOpNewLinkAnswersParseFailures(t *testing.T) {
	cases := []struct {
		name  string
		parse error
		want  error
	}{
		{"unsupported network", exonetapi.ErrUnsupportedNetwork, exonetapi.ErrUnsupportedNetwork},
		{"malformed address", errors.New("bad address"), exonetapi.ErrInvalidEndpoint},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sched := &settlingScheduler{}
			mod := opNewLinkModule(astral.GenerateIdentity(), &failingParseExonet{err: tc.parse}, sched)

			w := newRecordingWriter()
			if err := route(t, mod.OpNewLink, astral.GenerateIdentity(), "nodes.new_link?identity=peer&endpoint=tcp:192.0.2.1:1791", w); err != nil {
				t.Fatalf("route: %v", err)
			}

			requireRefusal(t, w, tc.want)
			if got := sched.scheduled(); len(got) != 0 {
				t.Fatalf("scheduled %v; want nothing", got)
			}
		})
	}
}

// TestOpNewLinkAnswersScheduleFailure: a scheduler that refuses the task
// answers its error.
func TestOpNewLinkAnswersScheduleFailure(t *testing.T) {
	errSched := errors.New("scheduler is down")
	mod := opNewLinkModule(astral.GenerateIdentity(), &stubExonet{}, &settlingScheduler{err: errSched})

	w := newRecordingWriter()
	if err := route(t, mod.OpNewLink, astral.GenerateIdentity(), "nodes.new_link?identity=peer", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	requireRefusal(t, w, errSched)
}

// TestOpNewLinkSchedulesEnsureTaskWithTrimmedStrategies: with no endpoint and
// strategies " basic , tor", the op schedules a forced EnsureLinkTask for the
// resolved identity with the trimmed strategy names.
func TestOpNewLinkSchedulesEnsureTaskWithTrimmedStrategies(t *testing.T) {
	target := astral.GenerateIdentity()
	sched := &settlingScheduler{}
	mod := opNewLinkModule(target, &stubExonet{}, sched)
	dir := mod.Deps.Dir.(*resolvingDir)

	w := newRecordingWriter()
	q := "nodes.new_link?identity=peer&strategies=%20basic%20,%20tor"
	if err := route(t, mod.OpNewLink, astral.GenerateIdentity(), q, w); err != nil {
		t.Fatalf("route: %v", err)
	}
	w.answers(t)

	tasks := sched.scheduled()
	if len(tasks) != 1 {
		t.Fatalf("scheduled %d tasks (%v); want one", len(tasks), tasks)
	}
	ensure, ok := tasks[0].(*EnsureLinkTask)
	if !ok {
		t.Fatalf("scheduled %T; want *EnsureLinkTask", tasks[0])
	}
	if want := []string{"basic", "tor"}; !slices.Equal(ensure.Strategies, want) {
		t.Errorf("Strategies = %q; want %q", ensure.Strategies, want)
	}
	if !ensure.Create {
		t.Error("Create is false; want a forced new link")
	}
	if !ensure.Target.IsEqual(target) {
		t.Errorf("Target = %v; want %v", ensure.Target, target)
	}
	if got := dir.names(); !slices.Equal(got, []string{"peer"}) {
		t.Errorf("directory was asked %q; want [peer]", got)
	}
}

// TestOpNewLinkDefaultsToEveryRegisteredStrategy: with no strategies argument
// the EnsureLinkTask lists every registered strategy factory.
func TestOpNewLinkDefaultsToEveryRegisteredStrategy(t *testing.T) {
	sched := &settlingScheduler{}
	mod := opNewLinkModule(astral.GenerateIdentity(), &stubExonet{}, sched)
	mod.strategyFactories.Set("basic", opNewLinkFactory{})
	mod.strategyFactories.Set("nat", opNewLinkFactory{})

	w := newRecordingWriter()
	if err := route(t, mod.OpNewLink, astral.GenerateIdentity(), "nodes.new_link?identity=peer", w); err != nil {
		t.Fatalf("route: %v", err)
	}
	w.answers(t)

	tasks := sched.scheduled()
	if len(tasks) != 1 {
		t.Fatalf("scheduled %d tasks (%v); want one", len(tasks), tasks)
	}
	ensure, ok := tasks[0].(*EnsureLinkTask)
	if !ok {
		t.Fatalf("scheduled %T; want *EnsureLinkTask", tasks[0])
	}
	got := slices.Clone(ensure.Strategies)
	slices.Sort(got)
	if want := []string{"basic", "nat"}; !slices.Equal(got, want) {
		t.Errorf("Strategies = %q; want %q", got, want)
	}
}

// TestOpNewLinkAnswersTaskFailure: a task that finishes with an error answers
// that error.
func TestOpNewLinkAnswersTaskFailure(t *testing.T) {
	errLink := errors.New("no route to peer")
	sched := &settlingScheduler{settle: func(task scheduler.Task) {
		task.(*EnsureLinkTask).Err = errLink
	}}
	mod := opNewLinkModule(astral.GenerateIdentity(), &stubExonet{}, sched)

	w := newRecordingWriter()
	if err := route(t, mod.OpNewLink, astral.GenerateIdentity(), "nodes.new_link?identity=peer", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	requireRefusal(t, w, errLink)
}

// TestOpNewLinkWithEndpointSchedulesCreateTaskAndAnswersItsLink: a parsed
// endpoint schedules a CreateLinkTask for the resolved identity and endpoint,
// and the op answers the link_info the task produced.
func TestOpNewLinkWithEndpointSchedulesCreateTaskAndAnswersItsLink(t *testing.T) {
	target := astral.GenerateIdentity()
	info := &nodesapi.LinkInfo{
		ID:             astral.NewNonce(),
		LocalIdentity:  astral.GenerateIdentity(),
		RemoteIdentity: target,
	}
	sched := &settlingScheduler{settle: func(task scheduler.Task) {
		task.(*CreateLinkTask).Info = info
	}}
	mod := opNewLinkModule(target, &parsingExonet{}, sched)

	w := newRecordingWriter()
	q := "nodes.new_link?identity=peer&endpoint=tcp:192.0.2.1:1791"
	if err := route(t, mod.OpNewLink, astral.GenerateIdentity(), q, w); err != nil {
		t.Fatalf("route: %v", err)
	}

	got := w.answers(t)
	if len(got) != 1 {
		t.Fatalf("answered %d objects (%v); want one link_info", len(got), got)
	}
	answered, ok := got[0].(*nodesapi.LinkInfo)
	if !ok {
		t.Fatalf("answered %v; want a link_info", got[0])
	}
	if answered.ID != info.ID {
		t.Errorf("answered link %v; want %v", answered.ID, info.ID)
	}

	tasks := sched.scheduled()
	if len(tasks) != 1 {
		t.Fatalf("scheduled %d tasks (%v); want one", len(tasks), tasks)
	}
	create, ok := tasks[0].(*CreateLinkTask)
	if !ok {
		t.Fatalf("scheduled %T; want *CreateLinkTask", tasks[0])
	}
	if !create.Target.IsEqual(target) {
		t.Errorf("Target = %v; want %v", create.Target, target)
	}
	if create.Endpoint.Network() != "tcp" || create.Endpoint.Address() != "192.0.2.1:1791" {
		t.Errorf("Endpoint = %v:%v; want tcp:192.0.2.1:1791", create.Endpoint.Network(), create.Endpoint.Address())
	}
}
