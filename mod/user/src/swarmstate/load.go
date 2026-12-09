package swarmstate

import "github.com/astralp2p/astral-go/astral"

// loadPasses is the number of admission passes over the files Load and Rescan
// read.
//
// why: an entry rests on at most two levels of anchors (a membership, then a
// proposal under a signature), so three passes admit every entry whose
// anchors are on disk, in any listing order.
const loadPasses = 3

// Load indexes the entries in Files without firing hooks, then closes Loaded.
// A file is skipped when it cannot be read, fails the checks of Add, is not
// named by its entry's ID, or is not accepted by Admit within three passes.
// Load fails only when the listing fails or ctx ends; Loaded stays open then.
func (s *Store) Load(ctx *astral.Context) error {
	added, err := s.reindex(ctx)
	// why: Load fires no hooks, so Await need not wait on its entries.
	for _, e := range added {
		s.applied(e.id)
	}
	if err != nil {
		return err
	}
	if s.loadedOnce.CompareAndSwap(false, true) {
		close(s.loaded)
	}
	return nil
}

// Loaded is closed once Load has indexed Files.
func (s *Store) Loaded() <-chan struct{} {
	return s.loaded
}

// Rescan indexes the files written outside Add, as Load does, and fires the
// OnAdded hooks for each. It forgets an entry whose file is gone, so sync
// pulls it back. It is called after Load.
func (s *Store) Rescan(ctx *astral.Context) error {
	added, err := s.reindex(ctx)
	for _, e := range added {
		id := e.id
		for _, fn := range s.addedHooks() {
			fn(&id, e.obj)
		}
		s.applied(e.id)
	}
	return err
}

// reindex lists Files, forgets the entries whose files are gone and indexes
// the new files. It returns the entries it indexed, in order.
func (s *Store) reindex(ctx *astral.Context) ([]entry, error) {
	// why: addMu keeps the listing and the index in step with Add, so an entry
	// written after the listing is not forgotten.
	s.addMu.Lock()
	defer s.addMu.Unlock()

	names, err := s.files.List(ctx)
	if err != nil {
		return nil, err
	}

	seen := s.forget(names)
	var pending []entry
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		if e := s.readFile(ctx, name); e != nil {
			pending = append(pending, *e)
		}
	}
	return s.admitPasses(pending), ctx.Err()
}

// forget drops the entries whose files are not in names and returns the names
// of the entries it keeps. The entries stay untouched when no file is gone.
func (s *Store) forget(names []string) map[string]bool {
	listed := make(map[string]bool, len(names))
	for _, name := range names {
		listed[name] = true
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	kept := make(map[string]bool, len(s.entries))
	dropped := 0
	for _, e := range s.entries {
		name := e.id.String()
		if !listed[name] {
			dropped++
			continue
		}
		kept[name] = true
	}
	if dropped == 0 {
		return kept
	}

	// why: a snapshot Each is iterating shares the old slice, so the kept
	// entries go into a new one instead of being moved in place.
	entries := make([]entry, 0, len(s.entries)-dropped)
	for _, e := range s.entries {
		if !kept[e.id.String()] {
			delete(s.byID, e.id)
			continue
		}
		entries = append(entries, e)
	}
	s.entries = entries
	return kept
}

// readFile returns the entry in the named file, or nil when the file cannot
// be read, fails the checks of Add, or is not named by its entry's ID.
//
// note: root callers can write the directory without Add, so a file is never
// trusted.
func (s *Store) readFile(ctx *astral.Context, name string) *entry {
	data, err := s.files.Read(ctx, name)
	if err != nil {
		return nil
	}
	obj, err := s.check(data)
	if err != nil {
		return nil
	}
	id, err := astral.ResolveObjectID(obj)
	if err != nil || id.String() != name {
		return nil
	}
	return &entry{id: *id, obj: obj}
}

// admitPasses indexes the pending entries Admit accepts and returns them in
// the order indexed. A NotYet entry is tried again in the next pass.
func (s *Store) admitPasses(pending []entry) []entry {
	var added []entry
	for pass := 0; pass < loadPasses && len(pending) > 0; pass++ {
		var notYet []entry
		for _, e := range pending {
			switch s.admit(s, e.obj) {
			case Accept:
				s.index(e.id, e.obj)
				added = append(added, e)
			case NotYet:
				notYet = append(notYet, e)
			}
		}
		pending = notYet
	}
	return added
}
