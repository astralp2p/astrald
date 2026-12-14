package swarmstate

import "github.com/astralp2p/astral-go/astral"

// loadPasses is the number of admission passes over the files Load and Rescan
// read.
//
// why: the deepest entry is the third management contract in a row that
// holders issue (c9_grant). It rests on the one before, that on the first,
// the first on a ManageSwarmAction contract the user issued, and that on a
// Membership: five levels, one per pass. A signature rests on a proposal,
// which rests on a membership. So five passes admit every entry whose anchors
// are on disk, in any listing order.
const loadPasses = 5

// Load indexes the entries in Files without firing hooks, then closes loaded,
// which Scan waits on. A file is skipped when it cannot be read, fails the
// checks of Add, is not named by its entry's kind and ID (Name), or is not
// accepted by Admit within loadPasses passes.
// Load fails only when the listing fails or ctx ends; loaded stays open then.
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

// Rescan indexes the files written outside Add, as Load does, fires the
// OnAdded hooks for each, and writes back the file of an indexed entry that is
// gone. It is called after Load.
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

// reindex lists Files, writes back the files of the indexed entries that are
// gone and indexes the new files. It returns the entries it indexed, in order.
func (s *Store) reindex(ctx *astral.Context) ([]entry, error) {
	// why: addMu keeps the listing and the index in step with Add, so an entry
	// Add writes during the scan is neither written back nor indexed twice.
	s.addMu.Lock()
	defer s.addMu.Unlock()

	names, err := s.files.List(ctx)
	if err != nil {
		return nil, err
	}

	seen := s.restore(ctx, names)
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

// restore writes back the file of each indexed entry whose name is not in
// names, and returns the names of the indexed entries.
//
// why: the set is grow-only, and the index holds each checked entry, so a
// file a root caller removed comes back from the index.
// note: an Expulsion dropped from the set would unban its subject on this
// node.
// fixme: a failed write is not reported; the next Rescan tries it again.
func (s *Store) restore(ctx *astral.Context, names []string) map[string]bool {
	listed := make(map[string]bool, len(names))
	for _, name := range names {
		listed[name] = true
	}

	indexed := map[string]bool{}
	for _, e := range s.snapshot() {
		name := Name(e.id, e.obj)
		indexed[name] = true
		if listed[name] {
			continue
		}
		if data, err := astral.EncodeBytes(e.obj, astral.Canonical()); err == nil {
			_, _ = s.files.Write(ctx, name, data)
		}
	}
	return indexed
}

// readFile returns the entry in the named file, or nil when the file cannot
// be read, fails the checks of Add, or is not named by its entry's kind and
// ID (Name).
//
// note: root callers can write the directory without Add, so a file is never
// trusted.
// fixme: a skipped file is not reported, so a damaged set is silent; Load and
// Rescan could return the skipped names for the module to log.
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
	if err != nil || Name(*id, obj) != name {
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
