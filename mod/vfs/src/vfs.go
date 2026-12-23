package vfs

import (
	"errors"
	"io"
	"math"
	"time"

	"github.com/astralp2p/astral-go/api/objects"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

var errOffsetPastEnd = errors.New("offset past the end of the file")

// vfs is the VFS of vfsID named name, as caller uses it.
type vfs struct {
	mod    *Module
	caller *astral.Identity
	id     *astral.Identity
	name   string // checked at the lookup, after the access
}

var _ vfsapi.VFS = (*vfs)(nil)

// Open returns the VFS of vfsID named name as caller uses it; a nil vfsID names the caller's own identity, and an
// empty name names vfsapi.DefaultName.
func (mod *Module) Open(caller, vfsID *astral.Identity, name string) vfsapi.VFS {
	if name == "" {
		name = vfsapi.DefaultName
	}
	return mod.vfsOf(caller, vfsID, name)
}

// openArg returns the VFS an op names. name is the op's name argument: nil when the op sent none, which names
// vfsapi.DefaultName.
//
// why: a name the op sent is kept as sent, so an empty one answers vfsapi.ErrInvalidName at the lookup, where Open
// would take it for the default.
func (mod *Module) openArg(caller, vfsID *astral.Identity, name *string) *vfs {
	return mod.vfsOf(caller, vfsID, argName(name))
}

// argName returns the VFS name an op argument names: vfsapi.DefaultName when the op sent none, else the name as
// sent.
func argName(name *string) string {
	if name == nil {
		return vfsapi.DefaultName
	}
	return *name
}

func (mod *Module) vfsOf(caller, vfsID *astral.Identity, name string) *vfs {
	if vfsID == nil {
		vfsID = caller
	}
	return &vfs{mod: mod, caller: caller, id: vfsID, name: name}
}

// volume checks want with the auth module, or else the evaluator of the VFS, then checks the name and finds the
// VFS, in the order of VFS 6, section 6. It creates a VFS that does not exist when the caller names its own and may
// create it (isHosted).
// why: the evaluator is asked here about the caller, never in the auth walk, which would ask it about an issuer.
// why: the name is checked after the access, so a caller without access learns nothing about it.
func (v *vfs) volume(ctx *astral.Context, want access) (*dbVolume, error) {
	action := want.action(v.caller, v.id, v.name)
	if !v.mod.Auth.Authorize(ctx, action) && !v.askEvaluator(ctx, action) {
		return nil, vfsapi.ErrNotPermitted
	}
	if err := vfsapi.ValidateVFSName(v.name); err != nil {
		return nil, err
	}

	vol, err := v.mod.db.findVolume(v.id, v.name)
	if !errors.Is(err, vfsapi.ErrNoSuchVFS) || !v.caller.IsEqual(v.id) || !v.mod.isHosted(ctx, v.caller) {
		return vol, err
	}
	if err = v.mod.CreateVFS(v.id, v.name); err != nil {
		return nil, err
	}
	return v.mod.db.findVolume(v.id, v.name)
}

// open is volume, then the path of want.
func (v *vfs) open(ctx *astral.Context, want access) (*dbVolume, []string, error) {
	vol, err := v.volume(ctx, want)
	if err != nil {
		return nil, nil, err
	}
	names, err := parsePath(want.path)
	return vol, names, err
}

func (v *vfs) Ls(ctx *astral.Context, path string) ([]*vfsapi.Entry, error) {
	vol, names, err := v.open(ctx, readAt(path))
	if err != nil {
		return nil, err
	}
	rows, err := v.mod.listFolder(vol, names)
	if err != nil {
		return nil, err
	}
	entries := make([]*vfsapi.Entry, 0, len(rows))
	for _, row := range rows {
		entry, err := v.mod.readEntry(vol, row)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (v *vfs) Stat(ctx *astral.Context, path string) (*vfsapi.Entry, error) {
	vol, names, err := v.open(ctx, readAt(path))
	if err != nil {
		return nil, err
	}
	row, err := v.mod.db.resolveEntry(vol, names)
	if err != nil {
		return nil, err
	}
	return v.mod.readEntry(vol, row)
}

func (v *vfs) Statfs(ctx *astral.Context) (*vfsapi.Info, error) {
	vol, err := v.volume(ctx, readAt(""))
	if err != nil {
		return nil, err
	}
	return v.mod.vfsInfo(vol)
}

// Read reads the content from the local group only, with the zone narrowed to the device zone; missing content is
// an error and no network lookup replaces it.
func (v *vfs) Read(ctx *astral.Context, path string, offset, limit uint64) (io.ReadCloser, error) {
	vol, names, err := v.open(ctx, readAt(path))
	if err != nil {
		return nil, err
	}
	id, err := v.mod.findFileID(vol, names)
	switch {
	case err != nil:
		return nil, err
	case offset > id.Size:
		return nil, errOffsetPastEnd
	}
	repo := v.mod.Objects.GetRepository(readRepository)
	if repo == nil {
		return nil, vfsapi.ErrNoStorage
	}
	// note: an offset equal to the size is a valid window of zero bytes, and a limit of 0 reads to the end.
	return repo.Read(ctx.LimitZone(astral.ZoneDevice), &id, int64(offset), int64(min(limit, math.MaxInt64)))
}

// Write answers is a folder and not a folder before the writer opens.
func (v *vfs) Write(ctx *astral.Context, path string) (vfsapi.FileWriter, error) {
	vol, names, err := v.open(ctx, writeAt(path))
	if err != nil {
		return nil, err
	}
	left, err := v.mod.computeAllowance(vol, names)
	if err != nil {
		return nil, err
	}
	w, err := v.mod.openWriter(ctx)
	if err != nil {
		return nil, err
	}
	return &fileWriter{mod: v.mod, vol: vol, names: names, w: w, left: left}, nil
}

func (v *vfs) Mkdir(ctx *astral.Context, path string) error {
	vol, names, err := v.open(ctx, writeAt(path))
	if err != nil {
		return err
	}
	return v.mod.changeVFS(vol, func(c *change) error { return c.createFolder(names) })
}

// Move needs both paths, each checked before either is parsed.
func (v *vfs) Move(ctx *astral.Context, from, to string) (entry *vfsapi.Entry, err error) {
	vol, err := v.volume(ctx, writeAt(from))
	if err == nil {
		_, err = v.volume(ctx, writeAt(to))
	}
	if err != nil {
		return nil, err
	}
	fromNames, err := parsePath(from)
	if err != nil {
		return nil, err
	}
	toNames, err := parsePath(to)
	if err != nil {
		return nil, err
	}
	err = v.mod.changeVFS(vol, func(c *change) (err error) {
		entry, err = c.moveEntry(fromNames, toNames)
		return err
	})
	return entry, err
}

func (v *vfs) Remove(ctx *astral.Context, path string, recursive bool) error {
	vol, names, err := v.open(ctx, writeAt(path))
	if err != nil {
		return err
	}
	return v.mod.changeVFS(vol, func(c *change) error { return c.removeEntry(names, recursive) })
}

func (v *vfs) Chtimes(ctx *astral.Context, path string, modTime time.Time) (entry *vfsapi.Entry, err error) {
	vol, names, err := v.open(ctx, writeAt(path))
	if err != nil {
		return nil, err
	}
	if !encodableTime(modTime) {
		return nil, vfsapi.ErrInvalidTime
	}
	err = v.mod.changeVFS(vol, func(c *change) (err error) {
		entry, err = c.touchEntry(names, modTimeColumn(modTime))
		return err
	})
	return entry, err
}

// fileWriter is vfsapi.FileWriter over an objects writer, cut off past left bytes.
type fileWriter struct {
	mod   *Module
	vol   *dbVolume
	names []string
	w     objects.Writer
	left  uint64
}

// why: a cut-off stream answers quota exceeded and its writer is discarded.
func (f *fileWriter) Write(p []byte) (int, error) {
	if uint64(len(p)) > f.left {
		return 0, vfsapi.ErrQuotaExceeded
	}
	f.left -= uint64(len(p))
	return f.w.Write(p)
}

func (f *fileWriter) Commit() (*vfsapi.Entry, error) {
	id, err := f.w.Commit()
	if err != nil {
		return nil, err
	}
	row, err := f.mod.recordFile(f.vol, f.names, *id)
	if err != nil {
		return nil, err
	}
	return row.toEntry(), nil
}

func (f *fileWriter) Discard() error { return f.w.Discard() }
