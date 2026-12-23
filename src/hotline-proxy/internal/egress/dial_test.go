package egress_test

import (
	"context"
	"net"
	"net/netip"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/egress"
)

var _ = Describe("The dialer", func() {
	It("says that the wait ended when no address was tried yet, as when the proxy stops while a relay starts", func() {
		sut := new(dialerSUT)
		conn, err := sut.dialStoppedWhileLookingUp()
		Expect(err).To(MatchError(context.Canceled))
		Expect(conn).To(BeNil())
		Expect(sut.tried).To(BeEmpty())
	})
})

// dialerSUT is the dialer over a resolver and a connector of its own, which
// open nothing.
type dialerSUT struct {
	stop  context.CancelFunc
	tried []string
}

// dialStoppedWhileLookingUp has the wait end just before the host is found.
// The dialer needs no clock, as it never gets to sharing out the wait.
func (s *dialerSUT) dialStoppedWhileLookingUp() (net.Conn, error) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	s.stop = stop
	return egress.NewDialer(s, s, nil, false).Dial(ctx, "tcp", "vendor.example:443")
}

func (s *dialerSUT) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	s.stop()
	return []netip.Addr{netip.MustParseAddr("203.0.113.7")}, nil
}

func (s *dialerSUT) DialContext(_ context.Context, _, address string) (net.Conn, error) {
	s.tried = append(s.tried, address)
	return nil, net.ErrClosed
}
