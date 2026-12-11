package user

import "sync"

// pullGroup runs the pulls of the members the swarm gains, each on its own
// goroutine, until the module stops.
//
// why not a sync.WaitGroup: a WaitGroup is never a struct field (.ai/rules.md),
// and an Add that races the Wait of a stop at zero would start a pull the stop
// does not wait for.
type pullGroup struct {
	mu      sync.Mutex
	running int
	// ended is nil until stop; stop sets it and it is closed once no pull
	// runs. No pull starts once it is set.
	ended chan struct{}
}

// start runs fn on its own goroutine, unless the group has stopped.
func (g *pullGroup) start(fn func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ended != nil {
		return
	}
	g.running++
	go func() {
		defer g.finish()
		fn()
	}()
}

// finish counts the end of one pull.
func (g *pullGroup) finish() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.running--
	if g.running == 0 && g.ended != nil {
		close(g.ended)
	}
}

// stop refuses every later pull and returns once the running ones have
// returned.
func (g *pullGroup) stop() {
	<-g.end()
}

// end marks the group stopped and returns the channel closed once no pull
// runs.
func (g *pullGroup) end() <-chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ended == nil {
		g.ended = make(chan struct{})
		if g.running == 0 {
			close(g.ended)
		}
	}
	return g.ended
}
