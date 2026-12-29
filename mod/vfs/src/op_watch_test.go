package vfs

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// watchTestMask holds every event a VFS raises.
const watchTestMask = vfsapi.InAllEvents

// watchTestOpen opens vfs.watch as caller on the VFS and reads the ack.
func watchTestOpen(t *testing.T, mod *Module, vol *dbVolume, caller *astral.Identity) *changeTestClient {
	t.Helper()

	c := changeTestRoute(t, mod.OpWatch, caller, map[string]any{"vfs": vol.Identity.String()})
	changeTestAck(t, c.receive())

	return c
}

func watchTestAsk(c *changeTestClient, req astral.Object) astral.Object {
	c.t.Helper()
	c.send(req)

	return c.receive()
}

// watchTestAdd adds a watch and returns its descriptor.
func watchTestAdd(c *changeTestClient, path string, mask astral.Uint32) astral.Int32 {
	c.t.Helper()

	answer := watchTestAsk(c, &vfsapi.AddWatch{Path: astral.String16(path), Mask: mask})
	wd, ok := answer.(*vfsapi.WatchDescriptor)
	if !ok {
		c.t.Fatalf("add_watch %v = %#v, want a watch descriptor", path, answer)
	}

	return wd.WD
}

func watchTestChange(t *testing.T, mod *Module, vol *dbVolume, fn func(c *change) error) {
	t.Helper()

	if err := mod.changeVFS(vol, fn); err != nil {
		t.Fatal(err)
	}
}

func watchTestWrite(t *testing.T, mod *Module, vol *dbVolume, path, content string) {
	t.Helper()

	names, err := parsePath(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = mod.recordFile(vol, names, contentID(content)); err != nil {
		t.Fatal(err)
	}
}

// watchTestShow formats an event as "<wd> <bits> <name> <id>", with the ID as the content it names.
func watchTestShow(ev *vfsapi.WatchEvent, contents ...string) string {
	bits := []struct {
		mask astral.Uint32
		name string
	}{
		{vfsapi.InModify, "MODIFY"}, {vfsapi.InAttrib, "ATTRIB"}, {vfsapi.InCloseWrite, "CLOSE_WRITE"},
		{vfsapi.InMovedFrom, "MOVED_FROM"}, {vfsapi.InMovedTo, "MOVED_TO"}, {vfsapi.InCreate, "CREATE"},
		{vfsapi.InDelete, "DELETE"}, {vfsapi.InDeleteSelf, "DELETE_SELF"}, {vfsapi.InMoveSelf, "MOVE_SELF"},
		{vfsapi.InQOverflow, "Q_OVERFLOW"}, {vfsapi.InIgnored, "IGNORED"}, {vfsapi.InIsDir, "ISDIR"},
	}

	var set []string
	for _, b := range bits {
		if ev.Mask&b.mask != 0 {
			set = append(set, b.name)
		}
	}

	id := "-"
	if !ev.ID.IsZero() {
		id = "?"
		for _, content := range contents {
			if contentID(content) == ev.ID {
				id = "=" + content
			}
		}
	}

	return fmt.Sprintf("%d %s %s %s", ev.WD, strings.Join(set, "|"), ev.Name, id)
}

// watchTestExpect reads one event per wanted line. Contents are the files the IDs may name.
func watchTestExpect(c *changeTestClient, want []string, contents ...string) (events []*vfsapi.WatchEvent) {
	c.t.Helper()

	var got []string
	for range want {
		answer := c.receive()
		ev, ok := answer.(*vfsapi.WatchEvent)
		if !ok {
			c.t.Fatalf("answer = %#v after %q, want an event", answer, got)
		}
		events = append(events, ev)
		got = append(got, watchTestShow(ev, contents...))
	}
	if !slices.Equal(got, want) {
		c.t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	return events
}

// TestWatchEventsMatchLinux runs each change with the watches given and checks its events. The events are those that
// Linux 7.0 raises for the same change on a native folder, without the IN_ATTRIB it raises before the IN_DELETE_SELF of
// a file. The tree is /a/b/g, /a/f and /z.
func TestWatchEventsMatchLinux(t *testing.T) {
	remove := func(names ...string) func(c *change) error {
		return func(c *change) error { return c.removeEntry(names, true) }
	}
	move := func(from, to []string) func(c *change) error {
		return func(c *change) error { _, err := c.moveEntry(from, to); return err }
	}
	touch := func(names ...string) func(c *change) error {
		return func(c *change) error { _, err := c.touchEntry(names, testModTime); return err }
	}
	write := func(content string, names ...string) func(c *change) error {
		return func(c *change) error {
			parent, err := c.makeFolders(names[:len(names)-1])
			if err != nil {
				return err
			}
			_, err = c.putFile(parent, names[len(names)-1], contentID(content))
			return err
		}
	}

	for name, tc := range map[string]struct {
		watches []string // the descriptors count from 1
		run     func(c *change) error
		want    []string
	}{
		"new file":       {[]string{"/a"}, write("n", "a", "n"), []string{"1 CREATE n =n", "1 MODIFY n =n", "1 CLOSE_WRITE n =n"}},
		"new empty file": {[]string{"/a"}, write("", "a", "n"), []string{"1 CREATE n =", "1 CLOSE_WRITE n ="}},
		"new parents": {[]string{"/", "/z"}, write("n", "z", "p", "q", "n"),
			[]string{"2 CREATE|ISDIR p -"}},
		"replaced file": {[]string{"/a", "/a/f"}, write("n", "a", "f"),
			[]string{"1 MODIFY f =n", "2 MODIFY  =n", "1 CLOSE_WRITE f =n", "2 CLOSE_WRITE  =n"}},
		"mkdir": {[]string{"/"}, func(c *change) error { return c.createFolder([]string{"n"}) },
			[]string{"1 CREATE|ISDIR n -"}},
		"touched file":   {[]string{"/a", "/a/f"}, touch("a", "f"), []string{"1 ATTRIB f =f", "2 ATTRIB  =f"}},
		"touched folder": {[]string{"/", "/a"}, touch("a"), []string{"1 ATTRIB|ISDIR a -", "2 ATTRIB|ISDIR  -"}},
		"moved file": {[]string{"/a", "/z", "/a/f"}, move([]string{"a", "f"}, []string{"z", "h"}),
			[]string{"1 MOVED_FROM f =f", "2 MOVED_TO h =f", "3 MOVE_SELF  =f"}},
		"moved folder": {[]string{"/a", "/z", "/a/b"}, move([]string{"a", "b"}, []string{"z", "h"}),
			[]string{"1 MOVED_FROM|ISDIR b -", "2 MOVED_TO|ISDIR h -", "3 MOVE_SELF  -"}},
		"renamed file": {[]string{"/a"}, move([]string{"a", "f"}, []string{"a", "h"}),
			[]string{"1 MOVED_FROM f =f", "1 MOVED_TO h =f"}},
		"removed file": {[]string{"/a", "/a/f"}, remove("a", "f"),
			[]string{"2 DELETE_SELF  -", "2 IGNORED  -", "1 DELETE f -"}},
		"removed tree": {[]string{"/", "/a", "/a/b"}, remove("a"),
			[]string{"3 DELETE g -", "3 DELETE_SELF  -", "3 IGNORED  -", "2 DELETE|ISDIR b -", "2 DELETE f -",
				"2 DELETE_SELF  -", "2 IGNORED  -", "1 DELETE|ISDIR a -"}},
	} {
		t.Run(name, func(t *testing.T) {
			mod, vol, _ := changeTestModule(t)
			a := addFolder(t, mod, vol, vol.RootID, "a")
			b := addFolder(t, mod, vol, a.ID, "b")
			addFile(t, mod, vol, b.ID, "g", "g")
			addFile(t, mod, vol, a.ID, "f", "f")
			addFolder(t, mod, vol, vol.RootID, "z")

			c := watchTestOpen(t, mod, vol, vol.Identity)
			for _, path := range tc.watches {
				watchTestAdd(c, path, watchTestMask)
			}
			watchTestChange(t, mod, vol, tc.run)

			events := watchTestExpect(c, tc.want, "", "f", "g", "n")
			var cookies []astral.Uint32
			for _, ev := range events {
				if ev.Mask&(vfsapi.InMovedFrom|vfsapi.InMovedTo) != 0 {
					cookies = append(cookies, ev.Cookie)
				} else if ev.Cookie != 0 {
					t.Errorf("cookie %v on %v", ev.Cookie, watchTestShow(ev))
				}
			}
			if len(cookies) > 0 && (len(cookies) != 2 || cookies[0] == 0 || cookies[0] != cookies[1]) {
				t.Errorf("move cookies = %v, want one non-zero pair", cookies)
			}

			// note: an unexpected object answers at once, so an event too many comes first.
			if answer := watchTestAsk(c, &astral.Ack{}); answer == nil || answer.ObjectType() == "mod.vfs.watch_event" {
				t.Errorf("answer = %#v, want no further event", answer)
			}
		})
	}
}

// TestWatchFollowsAMovedEntry: a watch stays on its entry through a move, and a removed and remade name is not watched.
func TestWatchFollowsAMovedEntry(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	addFile(t, mod, vol, vol.RootID, "f", "x")

	c := watchTestOpen(t, mod, vol, vol.Identity)
	watchTestAdd(c, "/f", vfsapi.InCloseWrite)
	watchTestChange(t, mod, vol, func(c *change) error {
		_, err := c.moveEntry([]string{"f"}, []string{"d", "g"})
		return err
	})
	watchTestWrite(t, mod, vol, "/d/g", "y")
	watchTestExpect(c, []string{"1 CLOSE_WRITE  =y"}, "y")

	watchTestChange(t, mod, vol, func(c *change) error { return c.removeEntry([]string{"d", "g"}, false) })
	watchTestExpect(c, []string{"1 IGNORED  -"})

	watchTestWrite(t, mod, vol, "/d/g", "z")
	changeTestErr(t, watchTestAsk(c, &vfsapi.RmWatch{WD: 1}), vfsapi.ErrInvalidWatch)
}

// TestWatchFailedChangeRaisesNothing: a change that creates a folder and then fails raises no event.
func TestWatchFailedChangeRaisesNothing(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	changeTestLowerLimits(t, mod, vol, 1, 100)

	c := watchTestOpen(t, mod, vol, vol.Identity)
	watchTestAdd(c, "/", watchTestMask)
	if _, err := mod.recordFile(vol, []string{"d", "f"}, contentID("xx")); !errors.Is(err, vfsapi.ErrQuotaExceeded) {
		t.Fatalf("recordFile = %v, want %v", err, vfsapi.ErrQuotaExceeded)
	}
	watchTestWrite(t, mod, vol, "/e", "")
	watchTestExpect(c, []string{"1 CREATE e =", "1 CLOSE_WRITE e ="}, "")
}

// TestWatchRequests checks the answers and the masks of add_watch and rm_watch.
func TestWatchRequests(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	mod.config.WatchLimit = 2
	addFile(t, mod, vol, vol.RootID, "f", "x")
	addFolder(t, mod, vol, vol.RootID, "d")
	c := watchTestOpen(t, mod, vol, vol.Identity)

	for _, tc := range []struct {
		path string
		mask astral.Uint32
		want error
	}{
		{"/f", 0, vfsapi.ErrInvalidMask},
		{"/f", vfsapi.InOneshot, vfsapi.ErrInvalidMask},
		{"/f", vfsapi.InModify | vfsapi.InIgnored, vfsapi.ErrInvalidMask},
		{"/f", vfsapi.InModify | vfsapi.InMaskAdd | vfsapi.InMaskCreate, vfsapi.ErrInvalidMask},
		{"/f", vfsapi.InModify | vfsapi.InOnlyDir, vfsapi.ErrNotAFolder},
		{"/f/x", vfsapi.InModify, vfsapi.ErrNotAFolder},
		{"/none", vfsapi.InModify, vfsapi.ErrNotFound},
		{"none", vfsapi.InModify, vfsapi.ErrInvalidPath},
	} {
		changeTestErr(t, watchTestAsk(c, &vfsapi.AddWatch{Path: astral.String16(tc.path), Mask: tc.mask}), tc.want)
	}

	watchTestAdd(c, "/f", vfsapi.InAttrib)
	if wd := watchTestAdd(c, "/f", vfsapi.InCloseWrite|vfsapi.InMaskAdd); wd != 1 {
		t.Errorf("a watched entry got the descriptor %v, want 1", wd)
	}
	changeTestErr(t, watchTestAsk(c, &vfsapi.AddWatch{Path: "/f", Mask: vfsapi.InModify | vfsapi.InMaskCreate}), vfsapi.ErrAlreadyExists)
	watchTestAdd(c, "/d", vfsapi.InCreate|vfsapi.InOneshot)
	changeTestErr(t, watchTestAsk(c, &vfsapi.AddWatch{Path: "/", Mask: vfsapi.InModify}), vfsapi.ErrTooManyWatches)

	watchTestChange(t, mod, vol, func(c *change) error { _, err := c.touchEntry([]string{"f"}, testModTime); return err })
	watchTestWrite(t, mod, vol, "/f", "y")
	watchTestWrite(t, mod, vol, "/d/n", "n")
	watchTestWrite(t, mod, vol, "/d/m", "m")
	watchTestExpect(c, []string{"1 ATTRIB  =x", "1 CLOSE_WRITE  =y", "2 CREATE n =n", "2 IGNORED  -"}, "x", "y", "n", "m")

	c.send(&vfsapi.RmWatch{WD: 1})
	watchTestExpect(c, []string{"1 IGNORED  -"})
	changeTestAck(t, c.receive())
	changeTestErr(t, watchTestAsk(c, &vfsapi.RmWatch{WD: 1}), vfsapi.ErrInvalidWatch)
}

// TestWatchAnswersAnUnexpectedObject: an object that is no request, also one without a type, is answered with an
// error_message and leaves the query open.
func TestWatchAnswersAnUnexpectedObject(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	c := watchTestOpen(t, mod, vol, vol.Identity)
	blob := astral.Blob("x")

	for _, obj := range []astral.Object{&astral.EOS{}, &blob} {
		answer := watchTestAsk(c, obj)
		if _, ok := answer.(*astral.ErrorMessage); !ok {
			t.Fatalf("the answer to %#v = %#v, want an error_message", obj, answer)
		}
		changeTestErr(t, answer, astral.NewErrUnexpectedObject(obj))
	}
	watchTestAdd(c, "/", vfsapi.InCreate)
}

// TestWatchRefusesAReusedRowID: an entry removed between the resolution of its path and the watch is not found, also
// when a new entry has its row ID.
func TestWatchRefusesAReusedRowID(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	watchTestWrite(t, mod, vol, "/old", "x")

	s, err := mod.vfsOf(vol.Identity, vol.Identity, defaultName).openWatchStream(testContext(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	row, err := s.resolveWatched(testContext(), &vfsapi.AddWatch{Path: "/old", Mask: vfsapi.InModify})
	if err != nil {
		t.Fatal(err)
	}

	watchTestChange(t, mod, vol, func(c *change) error { return c.removeEntry([]string{"old"}, false) })
	watchTestWrite(t, mod, vol, "/new", "x")
	if reused, err := mod.db.findEntry(row.ID); err != nil || reused.Name != "new" {
		t.Fatalf("the row ID %v names %+v, %v; want the new entry", row.ID, reused, err)
	}

	unlock := mod.lockVFS(vol.ID)
	defer unlock()
	if _, err = s.setWatch(row, vfsapi.InModify); !errors.Is(err, vfsapi.ErrNotFound) {
		t.Errorf("a watch on the removed entry = %v, want %v", err, vfsapi.ErrNotFound)
	}
}

// TestWatchAsksForAReadAtOpenAndOnEachAdd: a caller that lost its read adds no watch.
func TestWatchAsksForAReadAtOpenAndOnEachAdd(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	caller := astral.GenerateIdentity()
	args := map[string]any{"vfs": vol.Identity.String()}
	auth := mod.Auth.(*fakeAuth)

	changeTestErr(t, changeTestRoute(t, mod.OpWatch, caller, args).receive(), vfsapi.ErrNotPermitted)

	auth.clause(&vfsapi.ReadAction{}, caller, vol.Identity)
	c := watchTestOpen(t, mod, vol, caller)
	watchTestAdd(c, "/", watchTestMask)

	// note: the op waits for the next request here, so the test alone uses the clauses.
	clear(auth.clauses)
	changeTestErr(t, watchTestAsk(c, &vfsapi.AddWatch{Path: "/", Mask: watchTestMask}), vfsapi.ErrNotPermitted)
}

// TestWatchOpeningAsksForThePathItNames: the opening asks to read the path it names, and the whole VFS without one. An
// invalid path opens no stream.
func TestWatchOpeningAsksForThePathItNames(t *testing.T) {
	f := newEvaluatorFixture(t)
	vfs, e := f.vfsWithEvaluator(t, true)
	caller := astral.GenerateIdentity()
	open := func(path string) error {
		s, err := f.mod.vfsOf(caller, vfs, defaultName).openWatchStream(testContext(), path)
		if err == nil {
			s.close()
		}
		return err
	}

	for _, path := range []string{"/a", ""} {
		if err := open(path); err != nil {
			t.Fatalf("open with the path %q = %v", path, err)
		}
		if a, ok := e.asked[len(e.asked)-1].(*vfsapi.ReadAction); !ok || string(a.Path) != path {
			t.Errorf("the opening asked %v, want a read of %q", e.asked[len(e.asked)-1], path)
		}
	}
	if err := open("a"); !errors.Is(err, vfsapi.ErrInvalidPath) {
		t.Errorf("open with an invalid path = %v, want %v", err, vfsapi.ErrInvalidPath)
	}
}

// TestWatchStreamsEndWithTheirQuery: a closed query frees its place under the instance limit and its watches.
func TestWatchStreamsEndWithTheirQuery(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	mod.config.WatchInstanceLimit = 1

	first := watchTestOpen(t, mod, vol, vol.Identity)
	watchTestAdd(first, "/", watchTestMask)
	changeTestErr(t, changeTestCall(t, mod.OpWatch, vol, nil), vfsapi.ErrTooManyInstances)

	first.in.Close()
	first.waitClosed()

	watchTestWaitFreed(t, mod, vol)
	watchTestOpen(t, mod, vol, vol.Identity)
}

// TestWatchLimitsTheStreamsOfOneCaller: a caller that holds its limit of streams on a VFS of another identity opens no
// more until it closes one, while another caller and the VFS identity still open theirs.
func TestWatchLimitsTheStreamsOfOneCaller(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	mod.config.WatchCallerLimit = 2
	one, two := astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := mod.Auth.(*fakeAuth)
	open := func(caller *astral.Identity) (*watchStream, error) {
		return mod.vfsOf(caller, vol.Identity, defaultName).openWatchStream(testContext(), "")
	}

	var last *watchStream
	for _, caller := range []*astral.Identity{one, one, two, vol.Identity, vol.Identity, vol.Identity} {
		auth.clause(&vfsapi.ReadAction{}, caller, vol.Identity)
		s, err := open(caller)
		if err != nil {
			t.Fatalf("open as %v = %v", caller, err)
		}
		if caller == one {
			last = s
		}
	}
	if _, err := open(one); !errors.Is(err, vfsapi.ErrTooManyInstances) {
		t.Fatalf("open past the limit of the caller = %v, want %v", err, vfsapi.ErrTooManyInstances)
	}
	last.close()
	if _, err := open(one); err != nil {
		t.Errorf("open after a close = %v", err)
	}
}

// TestWatchEndsWithAnUnreadAnswer: a caller that closes its side with an answer unread frees its place, also when it
// keeps the other side open.
func TestWatchEndsWithAnUnreadAnswer(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	c := watchTestOpen(t, mod, vol, vol.Identity)

	<-c.send(&vfsapi.AddWatch{Path: "/", Mask: watchTestMask})
	c.in.Close()

	watchTestWaitFreed(t, mod, vol)
}

// TestWatchEndsOnTooManyUnreadAnswers: a caller that sends requests and reads no answer is closed at the limit.
func TestWatchEndsOnTooManyUnreadAnswers(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	mod.config.WatchQueueLimit = 4
	c := watchTestOpen(t, mod, vol, vol.Identity)

	requests := make([]astral.Object, 20)
	for i := range requests {
		requests[i] = &vfsapi.RmWatch{WD: 99}
	}
	c.send(requests...)

	watchTestWaitFreed(t, mod, vol)
}

// TestWatchEndsOnAStalledCaller: a caller that stays connected and stops reading frees its place after the send timeout.
func TestWatchEndsOnAStalledCaller(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	mod.config.WatchSendTimeout = 50 * time.Millisecond

	// the caller reads the ack and the descriptor, then nothing
	c := watchTestOpen(t, mod, vol, vol.Identity)
	watchTestAdd(c, "/", watchTestMask)
	watchTestWrite(t, mod, vol, "/a", "x")
	watchTestWaitFreed(t, mod, vol)

	// the caller does not read the ack, so its request is taken only when the node closes the channel
	c = changeTestRoute(t, mod.OpWatch, vol.Identity, map[string]any{"vfs": vol.Identity.String()})
	select {
	case <-c.send(&vfsapi.AddWatch{Path: "/", Mask: watchTestMask}):
	case <-time.After(changeTestWait):
		t.Fatal("the node waits for a caller that does not read the ack")
	}
	watchTestWaitFreed(t, mod, vol)
}

// TestWatchIdleCallerStays: the send timeout bounds a write, not the time between two events.
func TestWatchIdleCallerStays(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	mod.config.WatchSendTimeout = 200 * time.Millisecond
	c := watchTestOpen(t, mod, vol, vol.Identity)
	watchTestAdd(c, "/", vfsapi.InCreate)

	time.Sleep(2 * mod.config.WatchSendTimeout)
	watchTestWrite(t, mod, vol, "/a", "x")
	watchTestExpect(c, []string{"1 CREATE a =x"}, "x")
}

// watchTestWaitFreed waits until no query is open on the VFS and checks that no watch is left.
func watchTestWaitFreed(t *testing.T, mod *Module, vol *dbVolume) {
	t.Helper()

	watches, _ := mod.vfsWatches.Get(vol.ID)
	freed := func() bool {
		defer mod.lockVFS(vol.ID)()
		if watches.streams != 0 {
			return false
		}
		if len(watches.byEntry) != 0 {
			t.Error("a closed stream left a watch")
		}
		return true
	}

	for deadline := time.Now().Add(changeTestWait); !freed(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the query is still open")
		}
	}
}

// TestWatchSeesOneNamedVFS: a query watches the VFS it names, and gets no event of another VFS of the identity.
func TestWatchSeesOneNamedVFS(t *testing.T) {
	f := newNamedFixture(t)
	c := changeTestRoute(t, f.mod.OpWatch, f.id, map[string]any{"vfs": f.id.String(), "name": "a"})
	changeTestAck(t, c.receive())
	watchTestAdd(c, "/", vfsapi.InCreate)

	watchTestWrite(t, f.mod, f.b, "/other", "x")
	watchTestWrite(t, f.mod, f.a, "/own", "x")
	watchTestExpect(c, []string{"1 CREATE own =x"}, "x")

	for name, want := range map[string]error{"": vfsapi.ErrInvalidName, "c": vfsapi.ErrNoSuchVFS} {
		args := map[string]any{"vfs": f.id.String(), "name": name}
		changeTestErr(t, changeTestRoute(t, f.mod.OpWatch, f.id, args).receive(), want)
	}
}

// TestWatchSlowCallerOverflows: a caller that reads nothing delays no change and finds one overflow mark.
func TestWatchSlowCallerOverflows(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	mod.config.WatchQueueLimit = 4
	c := watchTestOpen(t, mod, vol, vol.Identity)
	watchTestAdd(c, "/", vfsapi.InCreate)

	const writes = 20
	for i := range writes {
		watchTestWrite(t, mod, vol, fmt.Sprintf("/%02d", i), "x")
	}

	created := 0
	for {
		ev, ok := c.receive().(*vfsapi.WatchEvent)
		if !ok {
			t.Fatal("no overflow mark")
		}
		if ev.Mask == vfsapi.InQOverflow {
			if ev.WD != -1 {
				t.Errorf("overflow on the descriptor %v, want -1", ev.WD)
			}
			break
		}
		created++
	}
	// note: one event may have left the queue for the sender.
	if created < 4 || created > 5 {
		t.Errorf("%d events before the overflow, want 4 or 5", created)
	}

	watchTestWrite(t, mod, vol, "/last", "x")
	watchTestExpect(c, []string{"1 CREATE last =x"}, "x")
}

// TestWatchQueueKeepsBatchesWhole: a batch that does not fit is dropped whole, equal events merge, and the event of an
// answer passes a full queue.
func TestWatchQueueKeepsBatchesWhole(t *testing.T) {
	ev := func(wd astral.Int32) *vfsapi.WatchEvent {
		return &vfsapi.WatchEvent{WD: wd, Mask: vfsapi.InModify}
	}
	q := newWatchQueue(3)

	q.queueEvents([]*vfsapi.WatchEvent{ev(1), ev(1), ev(2)})
	q.queueEvents([]*vfsapi.WatchEvent{ev(2)})
	q.queueEvents([]*vfsapi.WatchEvent{ev(3), ev(4)})
	q.queueEvents([]*vfsapi.WatchEvent{ev(5), ev(6)})
	q.queueEvents([]*vfsapi.WatchEvent{ev(7)})
	q.queueEvents([]*vfsapi.WatchEvent{ev(8), ev(9)})
	if err := q.queueAnswer(&vfsapi.WatchEvent{WD: 7, Mask: vfsapi.InIgnored}, &astral.Ack{}); err != nil {
		t.Fatal(err)
	}

	var got []astral.Int32
	for obj := q.pop(); obj != nil; obj = q.pop() {
		if ev, ok := obj.(*vfsapi.WatchEvent); ok {
			got = append(got, ev.WD)
		} else {
			got = append(got, 0)
		}
	}
	if want := []astral.Int32{1, 2, -1, 7, -1, 7, 0}; !slices.Equal(got, want) {
		t.Errorf("queued %v, want %v", got, want)
	}
	if q.events != 0 || q.answers != 0 {
		t.Errorf("an empty queue counts %d events and %d answers", q.events, q.answers)
	}
}

// TestWatchQueueMarksAnOverflowAfterTheLastMarkIsSent: a mark stands for the drops before it is sent, and a drop after
// that gets its own mark.
func TestWatchQueueMarksAnOverflowAfterTheLastMarkIsSent(t *testing.T) {
	q := newWatchQueue(1)
	drop := func() {
		q.queueEvents([]*vfsapi.WatchEvent{{WD: 1, Mask: vfsapi.InModify}, {WD: 2, Mask: vfsapi.InModify}})
	}

	for range 2 {
		drop()
		drop()
		if ev, ok := q.pop().(*vfsapi.WatchEvent); !ok || ev.Mask != vfsapi.InQOverflow {
			t.Fatalf("popped %#v, want an overflow mark", ev)
		}
		if obj := q.pop(); obj != nil {
			t.Fatalf("popped %#v after the mark, want nothing", obj)
		}
	}
}

// TestWatchQueueBoundsItsMarks: a sent mark leaves a later unsent mark standing, so a caller that reads slower than the
// VFS changes gathers no more marks than events.
func TestWatchQueueBoundsItsMarks(t *testing.T) {
	const limit, reads = 4, 10_000
	q := newWatchQueue(limit)
	wd := astral.Int32(0)
	change := func(events int) {
		batch := make([]*vfsapi.WatchEvent, events)
		for i := range batch {
			wd++
			batch[i] = &vfsapi.WatchEvent{WD: wd, Mask: vfsapi.InModify}
		}
		q.queueEvents(batch)
	}

	for range reads {
		q.pop()
		change(1)
		change(limit + 1)
	}
	if marks := uint64(len(q.items)) - q.events; marks > limit+1 {
		t.Errorf("%d marks wait beside %d events, want at most %d", marks, q.events, limit+1)
	}
}
