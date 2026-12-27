package vfs

import (
	"errors"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"gorm.io/gorm"
)

type DB struct {
	*gorm.DB
}

func (db *DB) migrate() error {
	if err := db.AutoMigrate(&dbVolume{}, &dbEntry{}, &dbReplacedDirectory{}, &dbDirGen{}, &dbIdentity{}); err != nil {
		return err
	}

	return db.seedDirGen()
}

// inTx runs fn in one transaction and commits it when fn returns nil.
func (db *DB) inTx(fn func(tx *DB) error) error {
	return db.Transaction(func(tx *gorm.DB) error { return fn(&DB{tx}) })
}

// findVolume returns the VFS of an identity with a name, or vfsapi.ErrNoSuchVFS.
func (db *DB) findVolume(id *astral.Identity, name string) (*dbVolume, error) {
	return db.findVolumeWhere("identity = ? AND name = ?", id, name)
}

// findVolumeByID returns the VFS with a volume ID, or vfsapi.ErrNoSuchVFS.
func (db *DB) findVolumeByID(volID int64) (*dbVolume, error) {
	return db.findVolumeWhere("id = ?", volID)
}

// findVolumeWhere returns the first VFS a condition selects, or vfsapi.ErrNoSuchVFS.
func (db *DB) findVolumeWhere(query string, args ...any) (*dbVolume, error) {
	var rows []dbVolume

	// why: Find with a limit, not First, so a miss logs no "record not found" line.
	err := db.Where(query, args...).Limit(1).Find(&rows).Error
	switch {
	case err != nil:
		return nil, err
	case len(rows) == 0:
		return nil, vfsapi.ErrNoSuchVFS
	}

	return &rows[0], nil
}

// hasVolume reports whether an identity has at least one VFS, whatever its name.
func (db *DB) hasVolume(id *astral.Identity) (bool, error) {
	_, err := db.findVolumeWhere("identity = ?", id)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, vfsapi.ErrNoSuchVFS):
		return false, nil
	}

	return false, err
}

// listVolumes returns every VFS in the order of creation.
func (db *DB) listVolumes() (volumes []*dbVolume, err error) {
	err = db.Order("id").Find(&volumes).Error

	return
}

// createVolume inserts a VFS with its root folder and returns it. The root is its own parent.
//
// why the order: the volume row comes first, so the root row gets its volume ID on insert; the root ID is
// written back to the volume after. The caller runs it in one transaction, so no reader sees either half.
func (db *DB) createVolume(id *astral.Identity, name string) (*dbVolume, error) {
	vol := &dbVolume{
		Identity: id,
		Name:     name,
	}
	if err := db.Create(vol).Error; err != nil {
		return nil, err
	}

	root := &dbEntry{
		VolumeID: vol.ID,
		Flags:    uint16(vfsapi.FlagFolder),
		ModTime:  nodeTime(),
	}
	if err := db.insertEntry(root); err != nil {
		return nil, err
	}

	root.ParentID = root.ID
	if err := db.Model(root).Update("parent_id", root.ID).Error; err != nil {
		return nil, err
	}

	vol.RootID = root.ID

	return vol, db.Model(vol).Update("root_id", root.ID).Error
}

// findEntry returns the row of an entry, or vfsapi.ErrNotFound.
func (db *DB) findEntry(rowID int64) (*dbEntry, error) {
	var rows []dbEntry

	err := db.Where("id = ?", rowID).Limit(1).Find(&rows).Error
	switch {
	case err != nil:
		return nil, err
	case len(rows) == 0:
		return nil, vfsapi.ErrNotFound
	}

	return &rows[0], nil
}

// findChild returns the entry called name in a folder, or vfsapi.ErrNotFound.
func (db *DB) findChild(parentID int64, name string) (*dbEntry, error) {
	var rows []dbEntry

	// note: the root is its own parent and has an empty name, which no valid name equals.
	err := db.Where("parent_id = ? AND name = ?", parentID, name).Limit(1).Find(&rows).Error
	switch {
	case err != nil:
		return nil, err
	case len(rows) == 0:
		return nil, vfsapi.ErrNotFound
	}

	return &rows[0], nil
}

// listChildren returns the entries of a folder in ascending byte order of name.
func (db *DB) listChildren(parentID int64) (rows []*dbEntry, err error) {
	// note: the root is its own parent, so the query leaves the root row itself out.
	err = db.Where("parent_id = ? AND id <> parent_id", parentID).Order("name").Find(&rows).Error

	return
}

// hasChildren reports whether a folder has at least one entry.
func (db *DB) hasChildren(parentID int64) (bool, error) {
	var n int64

	// note: the root is its own parent, so the query leaves the root row itself out.
	err := db.Model(&dbEntry{}).Where("parent_id = ? AND id <> parent_id", parentID).Count(&n).Error

	return n > 0, err
}

// resolveEntry walks the names from the root of a VFS and returns the row they name. No names give the root row.
//
// A missing name answers vfsapi.ErrNotFound. A file in the middle of the walk answers vfsapi.ErrNotAFolder. The
// last name may be a file or a folder.
func (db *DB) resolveEntry(vol *dbVolume, names []string) (*dbEntry, error) {
	row, err := db.findEntry(vol.RootID)
	if err != nil {
		return nil, err
	}

	for _, name := range names {
		if !row.isFolder() {
			return nil, vfsapi.ErrNotAFolder
		}

		if row, err = db.findChild(row.ID, name); err != nil {
			return nil, err
		}
	}

	return row, nil
}

// insertEntry inserts a new row at the next folder generation.
//
// why: a file row draws one too, so a row id reused by any row never meets a generation a compute read.
func (db *DB) insertEntry(row *dbEntry) (err error) {
	if row.DirGen, err = db.nextDirGen(); err != nil {
		return err
	}

	return db.Create(row).Error
}

// setEntryTime sets the modification time of one row.
func (db *DB) setEntryTime(rowID int64, modTime int64) error {
	return db.Model(&dbEntry{}).Where("id = ?", rowID).Update("mod_time", modTime).Error
}

// setEntryParent writes the parent and the name of one row.
func (db *DB) setEntryParent(rowID, parentID int64, name string) error {
	return db.Model(&dbEntry{}).Where("id = ?", rowID).
		Updates(map[string]any{"parent_id": parentID, "name": name}).Error
}

// setFileContent writes the content ObjectID and the modification time of one row.
func (db *DB) setFileContent(rowID int64, id *astral.ObjectID, modTime int64) error {
	return db.Model(&dbEntry{}).Where("id = ?", rowID).
		Updates(map[string]any{"object_id": id, "mod_time": modTime}).Error
}

// subtreeCTE names the rows of a subtree: the row bound to its parameter and every row below it.
//
// note: the walk goes down from a row that is not a root, so it never reaches the root, which is its own parent.
const subtreeCTE = `WITH RECURSIVE tree(id) AS (
	SELECT id FROM vfs__entries WHERE id = ?
	UNION
	SELECT e.id FROM vfs__entries e JOIN tree t ON e.parent_id = t.id
) SELECT id FROM tree`

// walkSubtree calls fn for a row and every row below it, the deepest rows first and by name within one depth. A row
// has its ID, ParentID, Name and Flags only.
//
// note: fn makes no query; the walk holds the one connection.
func (db *DB) walkSubtree(rowID int64, fn func(row *dbEntry)) error {
	rows, err := db.Raw(`WITH RECURSIVE tree(id, depth) AS (
		SELECT id, 0 FROM vfs__entries WHERE id = ?
		UNION ALL
		SELECT e.id, t.depth + 1 FROM vfs__entries e JOIN tree t ON e.parent_id = t.id
	) SELECT e.id, e.parent_id, e.name, e.flags FROM tree t JOIN vfs__entries e ON e.id = t.id
	ORDER BY t.depth DESC, e.name`, rowID).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var row dbEntry
		if err = rows.Scan(&row.ID, &row.ParentID, &row.Name, &row.Flags); err != nil {
			return err
		}
		fn(&row)
	}

	return rows.Err()
}

// ancestorsCTE names the rows of a path: the row bound to its parameter and every row above it, up to the root.
//
// note: the root is its own parent, and UNION drops a repeated row, so the recursion ends there.
const ancestorsCTE = `WITH RECURSIVE ancestors(id, parent_id) AS (
	SELECT id, parent_id FROM vfs__entries WHERE id = ?
	UNION
	SELECT e.id, e.parent_id FROM vfs__entries e JOIN ancestors a ON e.id = a.parent_id
) SELECT id FROM ancestors`

// deleteSubtree deletes a row and every row below it. The cached ObjectIDs of the folders it deletes are noted as
// replaced at now.
func (db *DB) deleteSubtree(rowID, now int64) error {
	if err := db.noteFolderIDsIn(subtreeCTE, rowID, now); err != nil {
		return err
	}

	return db.Exec(`DELETE FROM vfs__entries WHERE id IN (`+subtreeCTE+`)`, rowID).Error
}

// clearFolderIDs clears the cached ObjectID of a folder and of every folder above it, up to the root, and sets
// their generations to the next one of the node. The cleared ObjectIDs are noted as replaced at now.
//
// A change in a folder, or below it, calls this with the row of the folder. A file row is never cleared, so a
// call with the row of a file clears the folders above it only.
//
// why: the generation moves on an already cleared slot too, so a compute that read the folder before this
// change never writes back.
// why: a file's ObjectID names its content and is never a cache.
func (db *DB) clearFolderIDs(folderID, now int64) error {
	if err := db.noteFolderIDsIn(ancestorsCTE, folderID, now); err != nil {
		return err
	}

	gen, err := db.nextDirGen()
	if err != nil {
		return err
	}

	return db.Exec(`UPDATE vfs__entries SET object_id = NULL, dir_gen = ?
		WHERE flags & ? != 0 AND id IN (`+ancestorsCTE+`)`, gen, uint16(vfsapi.FlagFolder), folderID).Error
}

// noteFolderIDsIn notes the cached ObjectIDs of the folders among the rows a CTE names as replaced at now.
//
// note: the latest note wins, so the grace time counts from the last replacement.
// note: the WHERE clause also settles SQLite's parse of ON CONFLICT after a SELECT.
func (db *DB) noteFolderIDsIn(cte string, rowID, now int64) error {
	return db.Exec(`INSERT INTO vfs__replaced_directories (object_id, noted_at)
		SELECT object_id, ? FROM vfs__entries
		WHERE flags & ? != 0 AND object_id IS NOT NULL AND id IN (`+cte+`)
		ON CONFLICT (object_id) DO UPDATE SET noted_at = excluded.noted_at`,
		now, uint16(vfsapi.FlagFolder), rowID).Error
}

// setFolderIDIfUnchanged caches a computed ObjectID in its row when the folder is still cleared at the generation
// the compute read. It reports whether the row took the ID.
//
// note: a generation is drawn once on the node (dbDirGen), so the row id and the generation name one folder state.
func (db *DB) setFolderIDIfUnchanged(rowID, gen int64, id astral.ObjectID) (bool, error) {
	res := db.Model(&dbEntry{}).
		Where("id = ? AND dir_gen = ? AND object_id IS NULL", rowID, gen).
		Update("object_id", &id)

	return res.RowsAffected == 1, res.Error
}

// countContent returns the bytes of file content a VFS holds by reading every file of it. Each distinct ObjectID
// counts once, and a folder counts nothing.
//
// note: the cost grows with the VFS; a change reads the stored usage instead (measureUsage).
func (db *DB) countContent(volID int64) (total uint64, err error) {
	rows, err := db.Model(&dbEntry{}).
		Where("volume_id = ? AND flags & ? = 0", volID, uint16(vfsapi.FlagFolder)).
		Distinct("object_id").
		Rows()
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	for rows.Next() {
		var id astral.ObjectID
		if err = rows.Scan(&id); err != nil {
			return 0, err
		}
		total += id.Size
	}

	return total, rows.Err()
}

// countEntries returns the number of entries of a VFS by counting them. The root is not counted.
func (db *DB) countEntries(volID int64) (count uint64, err error) {
	var n int64

	err = db.Model(&dbEntry{}).Where("volume_id = ? AND id <> parent_id", volID).Count(&n).Error

	return uint64(n), err
}

// vfsUsage is what the byte and inode limits of an identity measure, of one VFS or of all VFSes of the identity.
type vfsUsage struct {
	Bytes  uint64
	Inodes uint64
}

// measureUsage returns the stored usage of a VFS.
//
// why: every change keeps the stored usage in its transaction, so a change costs the same in any size of VFS.
func (db *DB) measureUsage(volID int64) (vfsUsage, error) {
	vol, err := db.findVolumeByID(volID)
	if err != nil {
		return vfsUsage{}, err
	}

	return vfsUsage{Bytes: uint64(vol.Bytes), Inodes: uint64(vol.Inodes)}, nil
}

// addUsage adds signed deltas to the stored usage of a VFS.
func (db *DB) addUsage(volID int64, bytes, inodes int64) error {
	return db.Model(&dbVolume{}).Where("id = ?", volID).Updates(map[string]any{
		"bytes":  gorm.Expr("bytes + ?", bytes),
		"inodes": gorm.Expr("inodes + ?", inodes),
	}).Error
}

// holdsContent reports whether a file of a VFS has the content ObjectID.
//
// note: the lookup uses idx_vfs__entries_volume_object, so it costs the same in any size of VFS.
func (db *DB) holdsContent(volID int64, id *astral.ObjectID) (bool, error) {
	var ids []int64

	err := db.Model(&dbEntry{}).
		Where("volume_id = ? AND object_id = ? AND flags & ? = 0", volID, id, uint16(vfsapi.FlagFolder)).
		Limit(1).Pluck("id", &ids).Error

	return len(ids) > 0, err
}

// findSubtreeContent returns the number of rows of a subtree and the distinct content ObjectIDs of its files.
func (db *DB) findSubtreeContent(rowID int64) (rows int64, ids []*astral.ObjectID, err error) {
	if err = db.Raw(`SELECT COUNT(*) FROM (`+subtreeCTE+`)`, rowID).Scan(&rows).Error; err != nil {
		return 0, nil, err
	}

	err = db.Model(&dbEntry{}).
		Where(`id IN (`+subtreeCTE+`) AND flags & ? = 0`, rowID, uint16(vfsapi.FlagFolder)).
		Distinct().Pluck("object_id", &ids).Error

	return rows, ids, err
}

// hasEntryWithObject reports whether a row has the ObjectID: the content of a file or the cached directory of a
// folder.
func (db *DB) hasEntryWithObject(objectID *astral.ObjectID) (bool, error) {
	var ids []int64

	err := db.Model(&dbEntry{}).Where("object_id = ?", objectID).Limit(1).Pluck("id", &ids).Error

	return len(ids) > 0, err
}

// identityHoldsObject reports whether any VFS of an identity has a file or a cached folder with the ObjectID.
//
// note: Pluck loads its rows before the caller goes on, so no cursor holds the one connection.
func (db *DB) identityHoldsObject(identity *astral.Identity, id *astral.ObjectID) (bool, error) {
	var ids []int64

	err := db.Model(&dbEntry{}).
		Joins("JOIN vfs__volumes v ON v.id = vfs__entries.volume_id").
		Where("vfs__entries.object_id = ? AND v.identity = ?", id, identity).
		Limit(1).Pluck("vfs__entries.id", &ids).Error

	return len(ids) > 0, err
}
