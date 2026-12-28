package vfs

import (
	"sync"
)

// lockVFS takes the lock of one VFS, by its volume ID, and returns the function that releases it.
//
// Every change to a VFS runs under its lock, so changes to one VFS happen one at a time. The lock is in-process
// and covers the database part of a change only. No operation waits for another module while it holds one.
// note: a lock is never dropped, because no operation deletes a VFS in this version.
// note: two named VFSes of one identity have two locks; the identity's limits are checked in the one database
// connection's transaction, which serializes their changes.
func (mod *Module) lockVFS(volID int64) (unlock func()) {
	mu, _ := mod.locks.Set(volID, &sync.Mutex{})
	mu.Lock()

	return mu.Unlock
}

// runLockedTx runs fn in one transaction under the lock of a VFS. The lock is taken before the transaction.
//
// note: fn calls no other module and no repository; the node has one database connection.
func (mod *Module) runLockedTx(volID int64, fn func(tx *DB) error) error {
	return mod.runLockedTxThen(volID, fn, nil)
}

// runLockedTxThen is runLockedTx that calls after once the transaction committed, still under the lock. A nil
// after is skipped.
//
// note: after does no IO and takes no lock that is held during IO; it updates the in-memory state of the background
// compute and of the watches.
func (mod *Module) runLockedTxThen(volID int64, fn func(tx *DB) error, after func()) error {
	unlock := mod.lockVFS(volID)
	defer unlock()

	if err := mod.db.inTx(fn); err != nil {
		return err
	}

	if after != nil {
		after()
	}

	return nil
}
