package ingress

import (
	"net"
	"sync"
)

// Socket is one open port or socket file. Listeners take its connections
// one at a time: when a reload replaces a listener, the new one takes the
// socket over without closing it, so an app never finds the port closed,
// and the old one finishes the calls it has (Peter, 2026-12-20).
type Socket struct {
	port net.Listener
	mu   sync.Mutex
	// taker gets the connections from now on, and changed is closed when
	// another takes over.
	taker   *taker
	changed chan struct{}
	// closing is closed once the socket is closed.
	closing   chan struct{}
	closeOnce sync.Once
}

// accepted is what one Accept on the port gave.
type accepted struct {
	conn net.Conn
	err  error
}

// NewSocket takes connections from port and hands each to the listener
// that took the socket last.
func NewSocket(port net.Listener) *Socket {
	s := &Socket{port: port, changed: make(chan struct{}), closing: make(chan struct{})}
	// uncaught: the socket's accept loop, with no call data.
	go s.acceptAll()
	return s
}

// Take is a listener that gets the socket's connections from now on; the
// one that took it before gets none after this. Closing it leaves the
// socket open.
func (s *Socket) Take() net.Listener {
	t := &taker{socket: s, items: make(chan accepted), closed: make(chan struct{})}
	s.mu.Lock()
	s.taker = t
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
	return t
}

// Close closes the port itself.
func (s *Socket) Close() error {
	var err error
	s.closeOnce.Do(func() {
		close(s.closing)
		err = s.port.Close()
	})
	return err
}

// Addr is the port's address.
func (s *Socket) Addr() net.Addr { return s.port.Addr() }

// acceptAll hands each connection, or each error such as too many open
// files, to the current taker, until the socket is closed. An error goes
// on too, so the server that takes it waits before it tries again, as an
// HTTP server does.
func (s *Socket) acceptAll() {
	for {
		conn, err := s.port.Accept()
		select {
		case <-s.closing:
			if conn != nil {
				_ = conn.Close()
			}
			return
		default:
		}
		if !s.deliver(accepted{conn: conn, err: err}) && conn != nil {
			_ = conn.Close()
		}
	}
}

// deliver gives one accepted connection to the current taker, waiting
// for one while there is none or it is closed. It is false when the socket
// closed first.
func (s *Socket) deliver(a accepted) bool {
	for {
		s.mu.Lock()
		t, changed := s.taker, s.changed
		s.mu.Unlock()
		var items chan accepted
		var closed chan struct{}
		if t != nil {
			items, closed = t.items, t.closed
		}
		select {
		case items <- a:
			return true
		case <-closed:
			// The taker stopped: wait for the next one.
			select {
			case <-changed:
			case <-s.closing:
				return false
			}
		case <-changed:
		case <-s.closing:
			return false
		}
	}
}

// taker is a listener's share of a socket: its connections while it is
// the socket's current taker.
type taker struct {
	socket    *Socket
	items     chan accepted
	closed    chan struct{}
	closeOnce sync.Once
}

func (t *taker) Accept() (net.Conn, error) {
	select {
	case a := <-t.items:
		return a.conn, a.err
	case <-t.closed:
		return nil, net.ErrClosed
	case <-t.socket.closing:
		return nil, net.ErrClosed
	}
}

// Close stops this taker; the socket stays open for the next.
func (t *taker) Close() error {
	t.closeOnce.Do(func() { close(t.closed) })
	return nil
}

func (t *taker) Addr() net.Addr { return t.socket.Addr() }
