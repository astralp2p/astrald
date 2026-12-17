package mobile

import (
	"errors"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	"io"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	objectscli "github.com/astralp2p/astral-go/api/objects/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
)

// OpenObject opens the object's data through the node's objects module,
// starting at offset. The platform wrapper uses this to stream media to
// the system player. The returned reader is positioned at offset and
// reads until the end of the object; seeking is done by reopening at a
// new offset.
//
// The read uses the node's identity. An object the node's repositories
// do not hold is read from a swarm member through objects.read, unless
// the ID is partial.
func (n *Node) OpenObject(objectID string, offset int64) (*ObjectReader, error) {
	n.mu.Lock()
	cnode := n.cnode
	n.mu.Unlock()

	if cnode == nil || !n.running.Load() {
		return nil, errors.New("node not running")
	}

	id, err := astral.ParseID(objectID)
	if err != nil {
		return nil, err
	}

	mod, err := core.Load[objectsmod.Module](cnode, objectsapi.ModuleName)
	if err != nil {
		return nil, err
	}

	ctx := astral.NewContext(nil).
		WithIdentity(cnode.Identity()).
		WithZone(astral.ZoneAll)

	r, err := mod.ReadDefault().Read(ctx, id, offset, 0)
	switch {
	case err == nil:
		// why: a partial ID carries no size, so the player's length comes from the object the reader opened.
		return &ObjectReader{r: r, size: int64(r.ID().Size)}, nil
	case id.IsPartial():
		// why: a stream from a swarm member names no object, so a partial ID would leave the size unknown.
		return nil, err
	}

	// why: the swarm read lives in objects.read without a repo (mod/objects/src/op_read.go).
	stream, err := objectscli.New(cnode.Identity(), core.NewClientAs(cnode, cnode.Identity())).Read(ctx, id, offset, 0)
	if err != nil {
		return nil, err
	}

	return &ObjectReader{r: stream, size: int64(id.Size)}, nil
}

// CreateObject opens a writer into the node's default write repository.
// The platform wrapper uses this to store objects it produces (e.g. cover
// art extracted from media tags). Write the data, then Commit to get the
// object ID, or Discard to drop it.
func (n *Node) CreateObject() (*ObjectWriter, error) {
	n.mu.Lock()
	cnode := n.cnode
	n.mu.Unlock()

	if cnode == nil || !n.running.Load() {
		return nil, errors.New("node not running")
	}

	mod, err := core.Load[objectsmod.Module](cnode, objectsapi.ModuleName)
	if err != nil {
		return nil, err
	}

	ctx := astral.NewContext(nil).WithIdentity(cnode.Identity())

	w, err := mod.WriteDefault().Create(ctx, &objectsmod.CreateOpts{})
	if err != nil {
		return nil, err
	}

	return &ObjectWriter{w: w}, nil
}

// ObjectWriter writes a new object into the node's repository. Not safe
// for concurrent use.
type ObjectWriter struct {
	w objectsapi.Writer
}

// Write appends len(buf) bytes to the object.
func (w *ObjectWriter) Write(buf []byte) (int, error) {
	return w.w.Write(buf)
}

// Commit stores the object and returns its ID. Closes the writer.
func (w *ObjectWriter) Commit() (string, error) {
	id, err := w.w.Commit()
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

// Discard drops the data written so far and closes the writer.
func (w *ObjectWriter) Discard() {
	_ = w.w.Discard()
}

// ObjectReader streams an object's data. Not safe for concurrent use.
type ObjectReader struct {
	r    io.ReadCloser
	size int64
}

// Read fills buf with up to len(buf) bytes and returns the number of
// bytes read. A return of 0 means end of data (gomobile maps Go errors
// to exceptions, so EOF is signaled in-band instead).
func (r *ObjectReader) Read(buf []byte) (int, error) {
	if len(buf) == 0 {
		return 0, nil
	}
	for {
		n, err := r.r.Read(buf)
		if n > 0 {
			return n, nil
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return 0, nil
			}
			return 0, err
		}
	}
}

// Size returns the total size of the opened object in bytes, also when the
// requested ID was partial.
func (r *ObjectReader) Size() int64 {
	return r.size
}

// Close releases the underlying reader.
func (r *ObjectReader) Close() error {
	return r.r.Close()
}
