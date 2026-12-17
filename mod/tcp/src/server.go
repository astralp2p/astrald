package tcp

import (
	"context"
	"fmt"
	tcpmod "github.com/astralp2p/astrald/mod/tcp"
	"net"
	"sync"
	"sync/atomic"
	"time"

	tcpapi "github.com/astralp2p/astral-go/api/tcp"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/exonet"
)

var _ exonet.EphemeralListener = &Server{}

// Server is a TCP listener that wraps accepted connections and dispatches them through a caller-supplied handler.
// It supports graceful shutdown via Close or context cancellation; both paths are idempotent.
type Server struct {
	*Module
	listenPort astral.Uint16
	mu         sync.Mutex
	listener   net.Listener
	onAccept   exonet.EphemeralHandler
	closed     atomic.Bool
	closedCh   chan struct{}
}

func NewServer(module *Module, listenPort astral.Uint16, onAccept exonet.EphemeralHandler) *Server {
	return &Server{
		Module:     module,
		listenPort: listenPort,
		onAccept:   onAccept,
		closedCh:   make(chan struct{}),
	}
}

func (s *Server) Run(ctx *astral.Context) error {
	addr := fmt.Sprintf(":%d", s.listenPort)

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("tcp server/run: failed to listen on %v: %w", addr, err)
	}

	// why: a Close that ran before the bind has already closed closedCh and
	// found no listener to close, so Run releases the port itself.
	s.mu.Lock()
	if s.closed.Load() {
		s.mu.Unlock()
		_ = listener.Close()
		return nil
	}
	s.listener = listener
	s.mu.Unlock()

	endpoint, _ := tcpapi.ParseEndpoint(listener.Addr().String())

	s.log.Info("started server at %v", endpoint)
	go func() {
		select {
		case <-ctx.Done():
			s.Close()
		case <-s.Done():
		}
	}()

	for {
		rawConn, err := listener.Accept()
		if err != nil {
			if s.closed.Load() || ctx.Err() != nil {
				s.log.Info("stopped server at %v", endpoint)
				return nil
			}

			return fmt.Errorf("tcp server/run: accept failed: %w", err)
		}

		if tc, ok := rawConn.(*net.TCPConn); ok {
			tc.SetKeepAlive(true)
			tc.SetKeepAlivePeriod(30 * time.Second)
		}

		conn := tcpmod.WrapConn(rawConn, false, s.config.linkKeepalive())
		go func() {
			stopListener, err := s.onAccept(ctx, conn)
			if err != nil {
				conn.Close()
				s.log.Errorv(1, "tcp server/onAccept error from %v: %v", conn.RemoteEndpoint(), err)
				return
			}

			if stopListener {
				s.Close()
			}
		}()
	}
}

func (s *Server) Done() <-chan struct{} {
	return s.closedCh
}

// Close stops the server idempotently; concurrent or repeated calls are safe.
// It closes the done channel and the listener if Run has bound one. A Run that
// binds after Close releases the port and returns nil.
func (s *Server) Close() error {
	if !s.closed.CompareAndSwap(false, true) {
		return nil
	}

	s.mu.Lock()
	l := s.listener
	s.mu.Unlock()

	close(s.closedCh)
	if l != nil {
		return l.Close()
	}
	return nil
}

func (mod *Module) startServer(ctx context.Context) {
	listenPort := astral.Uint16(mod.config.ListenPort)
	srv := NewServer(mod, listenPort, mod.acceptAll)
	if err := srv.Run(astral.NewContext(ctx)); err != nil {
		mod.log.Errorv(1, "server error: %v", err)
	}
}
