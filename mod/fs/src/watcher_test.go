package fs

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

// newTimeoutWatcher builds a Watcher for the debounce tests alone.
//
// why no fsnotify instance: onWrite and onRemoved touch only mu, timeouts,
// WriteTimeout and OnWriteDone, so the watcher never reaches the kernel.
func newTimeoutWatcher(writeTimeout time.Duration, done func(string)) *Watcher {
	return &Watcher{
		WriteTimeout: writeTimeout,
		OnWriteDone:  done,
		timeouts:     map[string]*time.Time{},
	}
}

// TestWatcher_RemoveClearsPendingWriteTimeout: a path removed mid-debounce
// leaves no entry behind. No timing: the deadline is an hour out and never due.
func TestWatcher_RemoveClearsPendingWriteTimeout(t *testing.T) {
	w := newTimeoutWatcher(time.Hour, nil)

	w.onWrite("/x")
	w.mu.Lock()
	_, found := w.timeouts["/x"]
	w.mu.Unlock()
	if !found {
		t.Fatal("onWrite left no pending timeout to clear")
	}

	w.onRemoved("/x")

	w.mu.Lock()
	_, found = w.timeouts["/x"]
	w.mu.Unlock()
	if found {
		t.Error("onRemoved left the timeout entry behind; a later write will schedule no timer")
	}
}

// TestWatcher_RenameClearsPendingWriteTimeout: onRenamed delegates to
// onRemoved, so the rename path carries the same defect and the same fix.
func TestWatcher_RenameClearsPendingWriteTimeout(t *testing.T) {
	w := newTimeoutWatcher(time.Hour, nil)

	w.onWrite("/x")
	w.onRenamed("/x")

	w.mu.Lock()
	_, found := w.timeouts["/x"]
	w.mu.Unlock()
	if found {
		t.Error("onRenamed left the timeout entry behind; a later write will schedule no timer")
	}
}

// TestWatcher_AddTreeReturnsAddedPaths: a tree-mode Add reports the directories
// it watched, the regular files among them contributing nothing.
func TestWatcher_AddTreeReturnsAddedPaths(t *testing.T) {
	// why: the tree is built before NewWatcher, so no event reaches the worker
	// and the test observes Add's return alone.
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	w, err := NewWatcher()
	if err != nil {
		t.Fatalf("NewWatcher: %v", err)
	}
	defer w.Close()

	added, err := w.Add(root, true)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}

	slices.Sort(added)
	want := []string{root, filepath.Join(root, "sub")}
	if !slices.Equal(added, want) {
		t.Errorf("Add(tree) returned %v; want %v", added, want)
	}
}

// watcherEventWait bounds every wait for a watcher callback.
const watcherEventWait = 5 * time.Second

// watcherPathSink returns a callback that forwards each path to the returned
// channel without blocking the caller.
//
// why non-blocking: the callback runs on the watcher's worker goroutine, and
// a full channel must not stall event dispatch for the rest of the test.
func watcherPathSink() (chan string, func(string)) {
	ch := make(chan string, 16)
	return ch, func(path string) {
		select {
		case ch <- path:
		default:
		}
	}
}

// watcherRecvPath returns the next path from ch, failing the test when none
// arrives within watcherEventWait.
func watcherRecvPath(t *testing.T, ch <-chan string) string {
	t.Helper()
	select {
	case path := <-ch:
		return path
	case <-time.After(watcherEventWait):
		t.Fatalf("no callback within %v", watcherEventWait)
		return ""
	}
}

// watcherWatchTempDir starts a Watcher on a fresh temp dir, applying
// configure before the dir is added.
//
// why configure before Add: fsnotify's Add and its event reader share a lock,
// so callback fields written before Add are visible to the worker goroutine.
func watcherWatchTempDir(t *testing.T, configure func(*Watcher)) (*Watcher, string) {
	t.Helper()
	root := t.TempDir()

	w, err := NewWatcher()
	if err != nil {
		t.Fatalf("NewWatcher: %v", err)
	}
	t.Cleanup(func() { w.Close() })

	configure(w)

	if _, err := w.Add(root, false); err != nil {
		t.Fatalf("Add: %v", err)
	}
	return w, root
}

// watcherTreeWithSub builds root/sub/deep and returns a Watcher holding the
// whole tree.
func watcherTreeWithSub(t *testing.T) (w *Watcher, root, sub, deep string) {
	t.Helper()
	root = t.TempDir()
	sub = filepath.Join(root, "sub")
	deep = filepath.Join(sub, "deep")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	w, err := NewWatcher()
	if err != nil {
		t.Fatalf("NewWatcher: %v", err)
	}
	t.Cleanup(func() { w.Close() })

	if _, err := w.Add(root, true); err != nil {
		t.Fatalf("Add: %v", err)
	}
	return w, root, sub, deep
}

// TestWatcherRemoveTree: a tree-mode Remove drops the root and every watched
// path below it.
func TestWatcherRemoveTree(t *testing.T) {
	w, root, sub, deep := watcherTreeWithSub(t)

	if err := w.Remove(root, true); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	paths := w.Paths()
	for _, p := range []string{root, sub, deep} {
		if slices.Contains(paths, p) {
			t.Errorf("Paths() = %v; still holds %s after Remove(root, true)", paths, p)
		}
	}
}

// TestWatcherRemoveNonTreeKeepsSubdirs: a non-tree Remove drops the root alone.
func TestWatcherRemoveNonTreeKeepsSubdirs(t *testing.T) {
	w, root, sub, deep := watcherTreeWithSub(t)

	if err := w.Remove(root, false); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	paths := w.Paths()
	slices.Sort(paths)
	want := []string{sub, deep}
	if !slices.Equal(paths, want) {
		t.Errorf("Paths() = %v; want %v", paths, want)
	}
}

// TestWatcherRemoveNotWatched: removing a path never added returns the
// fsnotify error.
func TestWatcherRemoveNotWatched(t *testing.T) {
	w, err := NewWatcher()
	if err != nil {
		t.Fatalf("NewWatcher: %v", err)
	}
	defer w.Close()

	err = w.Remove(t.TempDir(), true)
	if !errors.Is(err, fsnotify.ErrNonExistentWatch) {
		t.Errorf("Remove(unwatched) = %v; want %v", err, fsnotify.ErrNonExistentWatch)
	}
}

// TestWatcherPathsAfterAdd: a non-tree Add makes the root the only watched path.
func TestWatcherPathsAfterAdd(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	w, err := NewWatcher()
	if err != nil {
		t.Fatalf("NewWatcher: %v", err)
	}
	defer w.Close()

	if _, err := w.Add(root, false); err != nil {
		t.Fatalf("Add: %v", err)
	}

	if paths := w.Paths(); !slices.Equal(paths, []string{root}) {
		t.Errorf("Paths() = %v; want [%s]", paths, root)
	}
}

// TestWatcherOnWriteFiresDoneOnce: one write fires OnWriteDone for its path
// and leaves no pending timeout behind.
func TestWatcherOnWriteFiresDoneOnce(t *testing.T) {
	done, onDone := watcherPathSink()
	w := newTimeoutWatcher(20*time.Millisecond, onDone)

	w.onWrite("/x")

	if path := watcherRecvPath(t, done); path != "/x" {
		t.Errorf("OnWriteDone(%q); want /x", path)
	}

	// note: the callback deletes the entry before it calls OnWriteDone.
	w.mu.Lock()
	n := len(w.timeouts)
	w.mu.Unlock()
	if n != 0 {
		t.Errorf("timeouts holds %d entries after OnWriteDone; want 0", n)
	}

	select {
	case path := <-done:
		t.Errorf("OnWriteDone(%q) fired a second time", path)
	case <-time.After(10 * w.WriteTimeout):
	}
}

// watcherDeadline returns the pending write deadline of path, if any.
func watcherDeadline(w *Watcher, path string) (time.Time, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	deadline, found := w.timeouts[path]
	if !found {
		return time.Time{}, false
	}
	return *deadline, true
}

// TestWatcherOnWriteDebouncesRepeatedWrites: a second write inside the window
// pushes the deadline out and OnWriteDone fires once.
func TestWatcherOnWriteDebouncesRepeatedWrites(t *testing.T) {
	const writeTimeout = 250 * time.Millisecond
	fired, onDone := watcherPathSink()
	w := newTimeoutWatcher(writeTimeout, onDone)

	w.onWrite("/x")
	first, found := watcherDeadline(w, "/x")
	if !found {
		t.Skipf("the first deadline passed before it was read; the runner stalled for %v", writeTimeout)
	}

	// why: the second write must read a later clock than the first, so a
	// pushed-out deadline differs from the first deadline.
	for !time.Now().After(first.Add(-writeTimeout)) {
		runtime.Gosched()
	}
	second := time.Now()
	w.onWrite("/x")
	pushed, found := watcherDeadline(w, "/x")

	// note: the deadline only grows, so before the first deadline no timer
	// has fired and the second write found the first entry.
	if time.Now().After(first) {
		t.Skipf("the second write ended after the first deadline; the runner stalled for %v", writeTimeout)
	}
	if !found {
		t.Fatal("the second write left no pending timeout")
	}
	if !pushed.After(first) {
		t.Errorf("deadline after the second write = %v; want later than the first deadline %v", pushed, first)
	}
	if want := second.Add(writeTimeout); pushed.Before(want) {
		t.Errorf("deadline after the second write is %v short of second write + WriteTimeout", want.Sub(pushed))
	}

	if path := watcherRecvPath(t, fired); path != "/x" {
		t.Errorf("OnWriteDone(%q); want /x", path)
	}

	select {
	case path := <-fired:
		t.Errorf("OnWriteDone(%q) fired a second time", path)
	case <-time.After(2 * writeTimeout):
	}
}

// TestWatcherWorkerDispatchesFileCreated: a file created in a watched dir
// reaches OnFileCreated with its path.
func TestWatcherWorkerDispatchesFileCreated(t *testing.T) {
	created, onCreated := watcherPathSink()
	_, root := watcherWatchTempDir(t, func(w *Watcher) {
		w.OnFileCreated = onCreated
		// why: the create also schedules a write timeout; a short one keeps
		// its sig.At goroutine from lingering for DefaultWriteTimeout.
		w.WriteTimeout = 10 * time.Millisecond
	})

	file := filepath.Join(root, "f.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	if path := watcherRecvPath(t, created); path != file {
		t.Errorf("OnFileCreated(%q); want %q", path, file)
	}
}

// TestWatcherWorkerDispatchesDirCreated: a directory created in a watched dir
// reaches OnDirCreated with its path.
func TestWatcherWorkerDispatchesDirCreated(t *testing.T) {
	created, onCreated := watcherPathSink()
	_, root := watcherWatchTempDir(t, func(w *Watcher) {
		w.OnDirCreated = onCreated
	})

	dir := filepath.Join(root, "sub")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	if path := watcherRecvPath(t, created); path != dir {
		t.Errorf("OnDirCreated(%q); want %q", path, dir)
	}
}

// watcherWatchTempFile starts a Watcher on a fresh temp dir that already holds
// one file, applying configure before the dir is added, and returns the file.
//
// why the file exists before Add: the Write and Remove events of an existing
// file do not depend on the platform also reporting the Create that made it.
func watcherWatchTempFile(t *testing.T, configure func(*Watcher)) string {
	t.Helper()
	root := t.TempDir()
	file := filepath.Join(root, "f.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	w, err := NewWatcher()
	if err != nil {
		t.Fatalf("NewWatcher: %v", err)
	}
	t.Cleanup(func() { w.Close() })

	configure(w)

	if _, err := w.Add(root, false); err != nil {
		t.Fatalf("Add: %v", err)
	}
	return file
}

// TestWatcherWorkerDispatchesWrite: appending to an existing file in a watched
// dir reaches OnWrite with its path.
func TestWatcherWorkerDispatchesWrite(t *testing.T) {
	written, onWritten := watcherPathSink()
	file := watcherWatchTempFile(t, func(w *Watcher) {
		w.OnWrite = onWritten
		// why: the write also schedules a write timeout; a short one keeps
		// its sig.At goroutine from lingering for DefaultWriteTimeout.
		w.WriteTimeout = 10 * time.Millisecond
	})

	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer f.Close()
	if _, err := f.WriteString("y"); err != nil {
		t.Fatalf("append: %v", err)
	}

	if path := watcherRecvPath(t, written); path != file {
		t.Errorf("OnWrite(%q); want %q", path, file)
	}
}

// TestWatcherWorkerDispatchesRemoved: removing an existing file in a watched
// dir reaches OnRemoved with its path.
func TestWatcherWorkerDispatchesRemoved(t *testing.T) {
	removed, onRemoved := watcherPathSink()
	file := watcherWatchTempFile(t, func(w *Watcher) {
		w.OnRemoved = onRemoved
	})

	if err := os.Remove(file); err != nil {
		t.Fatalf("remove: %v", err)
	}

	if path := watcherRecvPath(t, removed); path != file {
		t.Errorf("OnRemoved(%q); want %q", path, file)
	}
}
