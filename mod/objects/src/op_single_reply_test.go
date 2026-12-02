package objects

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
)

// opSingleReplyRoute routes q to fn and returns every object the op answered.
// note: route and call fix the origin and generate the caller; the register ops branch on both.
func opSingleReplyRoute(t *testing.T, fn any, q *astral.InFlightQuery) []astral.Object {
	t.Helper()

	op, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	ctx, cancel := astral.NewContext(nil).WithTimeout(partialTimeout)
	defer cancel()

	w := &bufferWriter{closed: make(chan struct{})}
	if _, err := op.RouteQuery(ctx, q, w); err != nil {
		t.Fatalf("%s: %v", q.QueryString, err)
	}
	return decodeReplies(t, awaitReply(t, w))
}

// opSingleReplyAs routes queryString to fn as caller, with no origin set.
func opSingleReplyAs(t *testing.T, fn any, caller *astral.Identity, queryString string) []astral.Object {
	t.Helper()

	return opSingleReplyRoute(t, fn, astral.Launch(query.New(caller, caller, queryString, nil)))
}

// opSingleReplyError fails unless replies hold exactly one error_message, and returns its text.
func opSingleReplyError(t *testing.T, replies []astral.Object) string {
	t.Helper()

	return only[*astral.ErrorMessage](t, replies).Error()
}

// opSingleReplyMemModule returns a Module with the default repositories, an allow-all Auth and a node identity.
func opSingleReplyMemModule(t *testing.T) *Module {
	t.Helper()

	mod := newTrackingModule(t)
	mod.Deps.Auth = &recordingAuth{verdict: true}
	mod.node = &identityNode{id: astral.GenerateIdentity()}
	return mod
}

// opSingleReplyRegistrar is one objects.register_* op, the role it authorizes and the providers of
// that role the module holds.
type opSingleReplyRegistrar struct {
	name  string
	role  astral.String8
	op    func(m *Module) any
	count func(m *Module) int
}

func opSingleReplyRegistrars() []opSingleReplyRegistrar {
	return []opSingleReplyRegistrar{
		{"objects.register_describer", auth.RoleDescriber, func(m *Module) any { return m.OpRegisterDescriber }, func(m *Module) int { return m.describers.Count() }},
		{"objects.register_finder", auth.RoleFinder, func(m *Module) any { return m.OpRegisterFinder }, func(m *Module) int { return m.finders.Count() }},
		{"objects.register_searcher", auth.RoleSearcher, func(m *Module) any { return m.OpRegisterSearcher }, func(m *Module) int { return m.searchers.Count() }},
	}
}

// opSingleReplyLease fails unless replies hold one RegistrationLease of want that expires
// want after a moment in [before, after], and returns it.
func opSingleReplyLease(t *testing.T, replies []astral.Object, want time.Duration, before, after time.Time) *objects.RegistrationLease {
	t.Helper()

	lease := only[*objects.RegistrationLease](t, replies)
	if got := lease.Duration.Duration(); got != want {
		t.Fatalf("lease duration %v; want %v", got, want)
	}
	expires := lease.ExpiresAt.Time()
	if expires.Before(before.Add(want)) || expires.After(after.Add(want)) {
		t.Fatalf("lease expires at %v; want within [%v, %v]", expires, before.Add(want), after.Add(want))
	}
	return lease
}

// TestOpNew_KnownTypeAnswersZeroValue asks for a registered type and gets its zero value.
func TestOpNew_KnownTypeAnswersZeroValue(t *testing.T) {
	f := newOpFixture(t)

	replies := call(t, f.mod.OpNew, queryOf("objects.new", "type="+astral.String8("").ObjectType()))

	got := only[*astral.String8](t, replies)
	if *got != "" {
		t.Fatalf("answered %q; want the zero value", *got)
	}
}

// TestOpNew_UnknownTypeAnswersNil asks for a type no registry knows and gets astral.Nil.
func TestOpNew_UnknownTypeAnswersNil(t *testing.T) {
	f := newOpFixture(t)

	only[*astral.Nil](t, call(t, f.mod.OpNew, queryOf("objects.new", "type=no.such.type")))
}

// TestOpGetBlueprint_UnknownTypeAnswersNotFound asks for an unknown type and gets ErrBlueprintNotFound naming it.
func TestOpGetBlueprint_UnknownTypeAnswersNotFound(t *testing.T) {
	f := newOpFixture(t)

	msg := opSingleReplyError(t, call(t, f.mod.OpGetBlueprint, queryOf("objects.get_blueprint", "type=no.such.type")))

	if want := astral.ErrBlueprintNotFound.Error() + ": no.such.type"; msg != want {
		t.Fatalf("answered %q; want %q", msg, want)
	}
}

// TestOpGetBlueprint_KnownTypeAnswersBlueprint asks for objects.Descriptor and gets its blueprint.
func TestOpGetBlueprint_KnownTypeAnswersBlueprint(t *testing.T) {
	f := newOpFixture(t)
	typeName := (&objects.Descriptor{}).ObjectType()

	bp := only[*astral.Blueprint](t, call(t, f.mod.OpGetBlueprint, queryOf("objects.get_blueprint", "type="+typeName)))

	if string(bp.Type) != typeName {
		t.Fatalf("blueprint of %q; want %q", bp.Type, typeName)
	}
}

// TestOpNewMem_InvalidSizeAddsNothing passes a size ParseSize rejects and gets its error; no repository is added.
func TestOpNewMem_InvalidSizeAddsNothing(t *testing.T) {
	mod := opSingleReplyMemModule(t)
	_, parseErr := astral.ParseSize("bogus")
	if parseErr == nil {
		t.Fatal("ParseSize accepted bogus")
	}

	msg := opSingleReplyError(t, call(t, mod.OpNewMem, queryOf("objects.new_mem", "name=scratch", "size=bogus")))

	if msg != parseErr.Error() {
		t.Fatalf("answered %q; want %q", msg, parseErr.Error())
	}
	if repo := mod.GetRepository("scratch"); repo != nil {
		t.Fatalf("scratch registered as %v after a refused size", repo)
	}
}

// TestOpNewMem_AddsRepositoryToMemoryGroup creates a sized repository; it is registered with the
// requested size and listed in the memory group.
func TestOpNewMem_AddsRepositoryToMemoryGroup(t *testing.T) {
	mod := opSingleReplyMemModule(t)
	want, err := astral.ParseSize("1M")
	if err != nil {
		t.Fatalf("ParseSize(1M): %v", err)
	}

	only[*astral.Ack](t, call(t, mod.OpNewMem, queryOf("objects.new_mem", "name=scratch", "size=1M")))

	repo := mod.GetRepository("scratch")
	if repo == nil {
		t.Fatal("scratch is not registered")
	}
	// note: scratch holds no object, so its free space is its whole size.
	free, err := repo.Free(astral.NewContext(nil))
	if err != nil {
		t.Fatalf("scratch Free: %v", err)
	}
	if free != int64(want) {
		t.Fatalf("scratch has %d bytes free; want the requested %d", free, int64(want))
	}
	group, ok := mod.GetRepository(objects.RepoMemory).(*RepoGroup)
	if !ok {
		t.Fatalf("%v is not a group", objects.RepoMemory)
	}
	if members := group.List(); !slices.Contains(members, "scratch") {
		t.Fatalf("%v lists %v; want scratch", objects.RepoMemory, members)
	}
}

// TestOpNewMem_ExistingNameAnswersError names the default mem0 and gets an error; mem0 keeps its repository.
func TestOpNewMem_ExistingNameAnswersError(t *testing.T) {
	mod := opSingleReplyMemModule(t)
	before := mod.GetRepository("mem0")

	msg := opSingleReplyError(t, call(t, mod.OpNewMem, queryOf("objects.new_mem", "name=mem0")))

	if !strings.Contains(msg, "already added") {
		t.Fatalf("answered %q; want an error containing %q", msg, "already added")
	}
	if after := mod.GetRepository("mem0"); after != before {
		t.Fatalf("mem0 is %v after the refusal; want the original %v", after, before)
	}
}

// TestOpRemoveRepository_UnknownNameAnswersNotFound removes a name no repository holds.
func TestOpRemoveRepository_UnknownNameAnswersNotFound(t *testing.T) {
	f := newOpFixture(t)

	msg := opSingleReplyError(t, call(t, f.mod.OpRemoveRepository, queryOf("objects.remove_repository", "name=nope")))

	if want := "repository nope not found"; msg != want {
		t.Fatalf("answered %q; want %q", msg, want)
	}
}

// TestOpRemoveRepository_RemovesNamed removes a registered repository; the registry no longer holds it.
func TestOpRemoveRepository_RemovesNamed(t *testing.T) {
	f := newOpFixture(t)

	only[*astral.Ack](t, call(t, f.mod.OpRemoveRepository, queryOf("objects.remove_repository", "name=named")))

	if repo := f.mod.GetRepository("named"); repo != nil {
		t.Fatalf("named is still registered as %v", repo)
	}
}

// TestOpRegister_NodeIdentityRefused registers the node's own identity and gets ErrExternalRegistrationSelf.
func TestOpRegister_NodeIdentityRefused(t *testing.T) {
	for _, r := range opSingleReplyRegistrars() {
		t.Run(r.name, func(t *testing.T) {
			f := newOpFixture(t)
			before := r.count(f.mod)

			msg := opSingleReplyError(t, opSingleReplyAs(t, r.op(f.mod), f.mod.node.Identity(), r.name))

			if want := objectsmod.ErrExternalRegistrationSelf.Error(); msg != want {
				t.Fatalf("answered %q; want %q", msg, want)
			}
			if got := r.count(f.mod); got != before {
				t.Fatalf("%d providers after the refusal; want %d", got, before)
			}
		})
	}
}

// TestOpRegister_NoCallerRefused registers a nil and a zero caller and gets ErrInvalidSourceIdentity.
func TestOpRegister_NoCallerRefused(t *testing.T) {
	callers := []struct {
		name string
		id   *astral.Identity
	}{
		{"nil", nil},
		{"zero", &astral.Identity{}},
	}

	for _, r := range opSingleReplyRegistrars() {
		for _, c := range callers {
			t.Run(r.name+"/"+c.name, func(t *testing.T) {
				f := newOpFixture(t)
				before := r.count(f.mod)

				msg := opSingleReplyError(t, opSingleReplyAs(t, r.op(f.mod), c.id, r.name))

				if want := objectsmod.ErrInvalidSourceIdentity.Error(); msg != want {
					t.Fatalf("answered %q; want %q", msg, want)
				}
				if got := r.count(f.mod); got != before {
					t.Fatalf("%d providers after the refusal; want %d", got, before)
				}
			})
		}
	}
}

// TestOpRegister_NetworkOriginRefused routes a network-origin query and gets the origin refusal
// before Auth is asked.
func TestOpRegister_NetworkOriginRefused(t *testing.T) {
	for _, r := range opSingleReplyRegistrars() {
		t.Run(r.name, func(t *testing.T) {
			f := newOpFixture(t)
			before := r.count(f.mod)
			caller := astral.GenerateIdentity()
			q := astral.Launch(query.New(caller, caller, r.name, nil))
			q.Extra.Set("origin", astral.OriginNetwork)

			msg := opSingleReplyError(t, opSingleReplyRoute(t, r.op(f.mod), q))

			if want := astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error(); msg != want {
				t.Fatalf("answered %q; want %q", msg, want)
			}
			if asked := f.mod.Auth.(*recordingAuth).recorded(); len(asked) != 0 {
				t.Fatalf("Auth was asked %v; want no call", asked)
			}
			if got := r.count(f.mod); got != before {
				t.Fatalf("%d providers after the refusal; want %d", got, before)
			}
		})
	}
}

// TestOpRegister_NotPermittedRegistersNothing refuses the caller in Auth; the op answers ErrNotPermitted.
// Auth is asked once, for ServeObjects in the op's role with the caller as actor.
func TestOpRegister_NotPermittedRegistersNothing(t *testing.T) {
	for _, r := range opSingleReplyRegistrars() {
		t.Run(r.name, func(t *testing.T) {
			f := newOpFixture(t)
			recorder := &recordingAuth{verdict: false}
			f.mod.Deps.Auth = recorder
			before := r.count(f.mod)
			caller := astral.GenerateIdentity()

			msg := opSingleReplyError(t, opSingleReplyAs(t, r.op(f.mod), caller, r.name))

			if want := auth.ErrNotPermitted.Error(); msg != want {
				t.Fatalf("answered %q; want %q", msg, want)
			}
			if got := r.count(f.mod); got != before {
				t.Fatalf("%d providers after the refusal; want %d", got, before)
			}
			asked := recorder.recorded()
			if len(asked) != 1 {
				t.Fatalf("Auth was asked %v; want one ServeObjectsAction", asked)
			}
			action, ok := asked[0].(*auth.ServeObjectsAction)
			if !ok {
				t.Fatalf("Auth was asked %T; want *auth.ServeObjectsAction", asked[0])
			}
			if action.Role != r.role {
				t.Fatalf("authorized role %q; want %q", action.Role, r.role)
			}
			if !action.Actor().IsEqual(caller) {
				t.Fatalf("authorized actor %v; want the caller %v", action.Actor(), caller)
			}
		})
	}
}

// TestOpRegister_GrantsLease registers a fresh caller with no, an excessive and a moderate duration.
// The lease takes the default, the maximum and the requested duration, and one provider is added.
func TestOpRegister_GrantsLease(t *testing.T) {
	durations := []struct {
		name, arg string
		want      time.Duration
	}{
		{"default", "", defaultConfig.ExternalRegistrationLease},
		{"clamped", "duration=999h", defaultConfig.MaxExternalRegistrationLease},
		{"requested", "duration=30m", 30 * time.Minute},
	}

	for _, r := range opSingleReplyRegistrars() {
		for _, d := range durations {
			t.Run(r.name+"/"+d.name, func(t *testing.T) {
				f := newOpFixture(t)
				before := r.count(f.mod)

				start := time.Now()
				replies := call(t, r.op(f.mod), queryOf(r.name, d.arg))
				opSingleReplyLease(t, replies, d.want, start, time.Now())

				if got := r.count(f.mod); got != before+1 {
					t.Fatalf("%d providers; want %d", got, before+1)
				}
			})
		}
	}
}

// TestOpRegister_RepeatRenewsInPlace registers the same caller for 1h and then for 2h; the second
// lease expires 2h after the second call, and the module holds one provider for the caller.
func TestOpRegister_RepeatRenewsInPlace(t *testing.T) {
	for _, r := range opSingleReplyRegistrars() {
		t.Run(r.name, func(t *testing.T) {
			f := newOpFixture(t)
			before := r.count(f.mod)
			caller := astral.GenerateIdentity()

			start := time.Now()
			opSingleReplyLease(t, opSingleReplyAs(t, r.op(f.mod), caller, queryOf(r.name, "duration=1h")), time.Hour, start, time.Now())
			// why: the renewed expiry must follow from the second call's time and grant, not the first lease's.
			mid := time.Now()
			opSingleReplyLease(t, opSingleReplyAs(t, r.op(f.mod), caller, queryOf(r.name, "duration=2h")), 2*time.Hour, mid, time.Now())

			if got := r.count(f.mod); got != before+1 {
				t.Fatalf("%d providers; want %d", got, before+1)
			}
		})
	}
}
