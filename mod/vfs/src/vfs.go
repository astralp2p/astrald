package vfs

import (
	"errors"
	"io"
	"math"
	"time"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

var errOffsetPastEnd = errors.New("offset past the end of the file")

// vfs is the VFS vfsID as caller uses it.
type vfs struct {
	mod    *Module
	caller *astral.Identity
	id     *astral.Identity
}

var _ vfsapi.VFS = (*vfs)(nil)

// Open returns the VFS vfsID as caller uses it; a nil vfsID names the caller's own VFS.
func (mod *Module) Open(caller, vfsID *astral.Identity) vfsapi.VFS {
	return mod.vfsOf(caller, vfsID)
}

func (mod *Module) vfsOf(caller, vfsID *astral.Identity) *vfs {
	if vfsID == nil {
		vfsID = caller
	}
	return &vfs{mod: mod, caller: caller, id: vfsID}
}

// Authorize reports whether the caller may do want: it is the VFS identity or a root caller, or allows says yes.
func (v *vfs) Authorize(ctx *astral.Context, want access) bool {
	switch {
	case v.caller.IsZero():
		return false
	case v.caller.IsEqual(v.id), v.mod.isRootCaller(v.caller):
		return true
	}
	return v.allows(ctx, want)
}

// allows reports whether the auth module allows want, or else the evaluator of the VFS does.
// why: asked here, once about the caller, and never in the auth walk, which would ask it about a contract's issuer.
func (v *vfs) allows(ctx *astral.Context, want access) bool {
	action := want.action(v.caller, v.id)
	return v.mod.Auth.Authorize(ctx, action) || v.askEvaluator(ctx, action)
}

// volume checks want, then finds the VFS, in the order of VFS 6, section 6.
func (v *vfs) volume(ctx *astral.Context, want access) (*dbVolume, error) {
	if !v.Authorize(ctx, want) {
		return nil, vfsapi.ErrNotPermitted
	}
	return v.mod.db.findVolume(v.id)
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

// Write answers is a folder and not a folder before the writer opens (operator decision 2026-11-12).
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

func (v *vfs) Touch(ctx *astral.Context, path string, modTime time.Time) (entry *vfsapi.Entry, err error) {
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
	w     objectsapi.Writer
	left  uint64
}

// why: a cut-off stream answers quota exceeded and its writer is discarded (operator decision 2026-11-12).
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
