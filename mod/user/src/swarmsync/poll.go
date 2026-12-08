package swarmsync

import (
	"math/rand/v2"
	"time"

	"github.com/astralp2p/astral-go/astral"
)

// PollInterval is the period of Poll before jitter, and the backoff of a peer
// after an Add error that was neither ErrNotYet nor ErrRejected.
const PollInterval = 30 * time.Second

// pollJitter is the largest share of PollInterval added to one wait.
// why: nodes that start together would otherwise poll their peers together.
const pollJitter = 0.1

// Poll waits one jittered PollInterval on after, then calls changed for every
// node that nodes returns, and repeats until ctx ends.
// why one function: vfs.watch replaces it later and changed stays the same.
// note: the next wait starts when changed returns, so changed must not block.
func Poll(ctx *astral.Context, after func(time.Duration) <-chan time.Time, nodes func() []*astral.Identity, changed func(*astral.Identity)) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-after(PollInterval + time.Duration(rand.Float64()*pollJitter*float64(PollInterval))):
		}

		for _, node := range nodes() {
			changed(node)
		}
	}
}
