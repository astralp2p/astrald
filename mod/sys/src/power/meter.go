package power

import "time"

const (
	// readInterval is how often the node reads its power state.
	readInterval = 30 * time.Second
	// levelInterval is the least time between two offered changes of the battery
	// level alone.
	levelInterval = 60 * time.Second
)

// Meter turns what the node detects and what the host platform reports into the
// power state to offer.
//
// note: one goroutine at a time uses a Meter.
type Meter struct {
	read     func() State // Read in a node
	detected State
	readAt   time.Time

	offered State
	levelAt time.Time // the last offered change of the battery level
}

// NewMeter returns a Meter that has read the power state and offers it, given
// what the platform reports.
func NewMeter(read func() State, r Report) *Meter {
	m := &Meter{read: read}
	m.Refresh()
	m.offered = r.over(m.detected)
	return m
}

// Refresh reads the power state again.
func (m *Meter) Refresh() {
	m.readAt = time.Now()
	m.detected = m.read()
}

// Offer returns the state to offer, given what the platform reports, and how long
// until Refresh is due. It holds back a change of the battery level alone until
// levelInterval has passed since the last change of the level.
//
// note: the caller offers the returned state; the next Offer compares with it.
func (m *Meter) Offer(r Report) (offered State, refreshIn time.Duration) {
	refreshIn = readInterval - time.Since(m.readAt)

	next := r.over(m.detected)
	if next.onlyLevelDiffers(m.offered) {
		if held := levelInterval - time.Since(m.levelAt); held > 0 {
			// why min: a held level goes out as a fresh reading.
			return m.offered, min(refreshIn, held)
		}
	}

	if next.Battery.Level != m.offered.Battery.Level {
		m.levelAt = time.Now()
	}
	m.offered = next
	return next, refreshIn
}
