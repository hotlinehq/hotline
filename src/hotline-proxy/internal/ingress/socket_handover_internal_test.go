package ingress

import (
	"errors"
	"io"
	"net"
	"testing"
	"testing/synctest"
)

// A reload hands a port from one listener to the next without closing it
// (Peter, 2026-12-20): a connection that arrives between the two waits for
// the next listener. These run in a synctest bubble on a port made of
// channels, so synctest.Wait can tell when the connection waits, and each
// test reaches that wait every time (docs/flakes.md, rule 5). That is
// also why they are plain Go tests, as the simulation is: synctest needs
// the *testing.T that Ginkgo keeps to itself.
func TestSocketHandover(t *testing.T) {
	t.Run("keeps a connection that arrives once a listener stopped, for the next one", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			sut := forSocket(t)
			sut.ListenerStops()
			sut.AppConnects()
			synctest.Wait()
			sut.NextListenerStarts()
			if err := sut.NextListenerTakes(); err != nil {
				t.Fatalf("the next listener got no connection: %v", err)
			}
		})
	})

	t.Run("lets go of a waiting connection when the port closes", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			sut := forSocket(t)
			sut.ListenerStops()
			sut.AppConnects()
			synctest.Wait()
			sut.PortCloses()
			if !sut.AppIsCutOff() {
				t.Fatal("the app's connection is still open")
			}
		})
	})
}

// socketSUT is a port shared by listeners in turn, and an app connecting
// to it.
type socketSUT struct {
	t      *testing.T
	port   *channelPort
	socket *Socket
	first  net.Listener
	next   net.Listener
	app    net.Conn
}

func forSocket(t *testing.T) *socketSUT {
	port := &channelPort{conns: make(chan net.Conn), closed: make(chan struct{})}
	s := &socketSUT{t: t, port: port, socket: NewSocket(port)}
	s.first = s.socket.Take()
	t.Cleanup(s.close)
	return s
}

func (s *socketSUT) ListenerStops() {
	if err := s.first.Close(); err != nil {
		s.t.Fatal(err)
	}
}

// AppConnects hands the proxy's end of a new connection to the port.
func (s *socketSUT) AppConnects() {
	proxyEnd, appEnd := net.Pipe()
	s.app = appEnd
	s.port.conns <- proxyEnd
}

func (s *socketSUT) NextListenerStarts() { s.next = s.socket.Take() }

// NextListenerTakes accepts the waiting connection on the next listener.
func (s *socketSUT) NextListenerTakes() error {
	conn, err := s.next.Accept()
	if err == nil {
		_ = conn.Close()
	}
	return err
}

func (s *socketSUT) PortCloses() {
	if err := s.socket.Close(); err != nil {
		s.t.Fatal(err)
	}
}

// AppIsCutOff says whether the proxy closed the app's connection.
func (s *socketSUT) AppIsCutOff() bool {
	_, err := s.app.Read(make([]byte, 1))
	return errors.Is(err, io.EOF)
}

func (s *socketSUT) close() {
	if s.app != nil {
		_ = s.app.Close()
	}
	_ = s.socket.Close()
}

// channelPort is a port whose connections come from a channel.
type channelPort struct {
	conns  chan net.Conn
	closed chan struct{}
}

func (p *channelPort) Accept() (net.Conn, error) {
	select {
	case conn := <-p.conns:
		return conn, nil
	case <-p.closed:
		return nil, net.ErrClosed
	}
}

func (p *channelPort) Close() error {
	select {
	case <-p.closed:
	default:
		close(p.closed)
	}
	return nil
}

func (p *channelPort) Addr() net.Addr { return &net.TCPAddr{} }
