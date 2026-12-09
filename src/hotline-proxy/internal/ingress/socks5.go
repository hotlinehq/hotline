package ingress

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"hotline-proxy/internal/config"
)

// The bytes of SOCKS5 the proxy reads and sends: RFC 1928 for the greeting
// and the request, RFC 1929 for the sign-in with a user name.
const (
	socks5Version = 5
	// The ways to sign in an app may offer, and the answer that none of
	// them is taken.
	socks5NoSignIn  = 0
	socks5UserName  = 2
	socks5NoMethods = 0xFF
	// socks5SignInVersion is the version of the sign-in with a user name.
	socks5SignInVersion = 1
	// socks5Connect is the only command taken: reach a host over TCP.
	socks5Connect = 1
	// The kinds of address a request names.
	socks5IPv4     = 1
	socks5HostName = 3
	socks5IPv6     = 4
	// The replies the proxy sends.
	socks5Granted   = 0
	socks5NoCommand = 7
)

// errNotSocks5 is a greeting that is not usable SOCKS5.
var errNotSocks5 = errors.New("proxy: the greeting is not usable SOCKS5")

// socks5Request is what an app asked for in its SOCKS5 greeting.
type socks5Request struct {
	// user is the user name the app signed in with, empty when it did not
	// sign in.
	user string
	// command is the SOCKS5 command; only socks5Connect is served.
	command byte
	// host is a host name or an IP address, and port the port, as text.
	host, port string
}

// serveSocks5 takes the connections of apps that greet a socks5 listener,
// until it is closed.
func (h *Handler) serveSocks5(l net.Listener, li *Listening) {
	h.serveEach(l, func(conn net.Conn) { h.socks5(conn, li) })
}

// socks5 serves one connection to a socks5 listener: it reads the app's
// greeting, grants it at once, as CONNECT answers 200 before the proxy
// connects anywhere, and then serves the app's bytes as captured ones are,
// by the port the app asked for (Peter, 2026-12-09).
func (h *Handler) socks5(conn net.Conn, li *Listening) {
	start := h.Clock.Now()
	cfg := h.Config.Load()
	s := li.settings(cfg).Socks5
	// A SOCKS5 connection has no list of ECH outer names to relay: an
	// empty list relays none, so an app offering ECH sees it rejected and
	// retries without.
	src := &source{
		ingress: "socks5", id: s.Integration, passes: s.Passthrough.Passes, relays: config.Passthrough(nil).Passes,
		certificate: li.signer, cfg: cfg,
	}
	ctx := callNames(context.Background(), src.ingress, src.id, cfg)
	h.Catcher.RunConn(ctx, "socks5", conn, func() {
		_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
		reader := bufio.NewReaderSize(conn, maxHello)
		// An app that leaves, or the proxy stopping, ends the wait.
		stop := h.Tunnels.Closed.AfterFire(func() { _ = conn.SetReadDeadline(time.Now()) })
		_, err := reader.Peek(1)
		var req socks5Request
		errorType := ""
		if err == nil {
			req, errorType = readSocks5(reader, conn)
		}
		stop()
		switch {
		case err != nil:
			// The app left before sending anything: like a connection the
			// capture extension opens only to check the proxy is there,
			// that makes no record.
			_ = conn.Close()
			return
		case errorType != "":
			h.transparentRecord(ctx, src, conn, start, req.host, errorType)
			_ = conn.Close()
			return
		}
		src.id = s.Integration
		if req.user != "" {
			// As on CONNECT, a user name the config does not know is no
			// integration (Peter, 2026-12-09, Q2).
			src.id = ""
			if cfg.Integration(req.user).Known {
				src.id = req.user
			}
		}
		src.port, src.fallback = req.port, req.host
		named := callNames(context.Background(), src.ingress, src.id, cfg)
		h.serveByPort(named, conn, reader, src, start, s.HTTP(req.port))
	})
}

// readSocks5 reads an app's SOCKS5 greeting from r and answers it on w:
// the way to sign in, the sign-in, and the request. It grants a request to
// reach a host over TCP. When the greeting cannot be served it gives the
// error type of its record, with the host when the request named one.
func readSocks5(r *bufio.Reader, w io.Writer) (socks5Request, string) {
	var req socks5Request
	head, err := readN(r, 2)
	if err != nil || head[0] != socks5Version || head[1] == 0 {
		return req, "not_socks5"
	}
	methods, err := readN(r, int(head[1]))
	if err != nil {
		return req, "not_socks5"
	}
	// The sign-in with a user name is chosen when offered, as it names
	// the integration.
	method := byte(socks5NoMethods)
	switch {
	case slices.Contains(methods, socks5UserName):
		method = socks5UserName
	case slices.Contains(methods, socks5NoSignIn):
		method = socks5NoSignIn
	}
	if _, err := w.Write([]byte{socks5Version, method}); err != nil || method == socks5NoMethods {
		return req, "socks5_method_unsupported"
	}
	if method == socks5UserName {
		if req.user, err = readSignIn(r); err != nil {
			return req, "not_socks5"
		}
		// The password is not read: the user name only names the
		// integration, so every sign-in succeeds.
		if _, err := w.Write([]byte{socks5SignInVersion, 0}); err != nil {
			return req, "not_socks5"
		}
	}
	if req.command, req.host, req.port, err = readRequest(r); err != nil {
		return req, "not_socks5"
	}
	reply := byte(socks5Granted)
	if req.command != socks5Connect {
		reply = socks5NoCommand
	}
	// The proxy connects only once the app's bytes say where, so the reply
	// names no address of its own.
	if _, err := w.Write([]byte{socks5Version, reply, 0, socks5IPv4, 0, 0, 0, 0, 0, 0}); err != nil {
		return req, "not_socks5"
	}
	if reply != socks5Granted {
		return req, "socks5_command_unsupported"
	}
	return req, ""
}

// readSignIn reads the sign-in with a user name, and gives the user name.
// Its password is read and dropped.
func readSignIn(r *bufio.Reader) (string, error) {
	head, err := readN(r, 2)
	if err != nil || head[0] != socks5SignInVersion || head[1] == 0 {
		return "", errNotSocks5
	}
	user, err := readN(r, int(head[1]))
	if err != nil {
		return "", err
	}
	length, err := readN(r, 1)
	if err != nil {
		return "", err
	}
	if _, err := readN(r, int(length[0])); err != nil {
		return "", err
	}
	return string(user), nil
}

// readRequest reads a SOCKS5 request: its command, and the host and port it
// names. A host name is checked to be one, so the proxy never looks up or
// records anything else.
func readRequest(r *bufio.Reader) (command byte, host, port string, err error) {
	head, err := readN(r, 4)
	if err != nil || head[0] != socks5Version {
		return 0, "", "", errNotSocks5
	}
	var address []byte
	switch head[3] {
	case socks5IPv4:
		address, err = readN(r, net.IPv4len)
	case socks5IPv6:
		address, err = readN(r, net.IPv6len)
	case socks5HostName:
		var length []byte
		if length, err = readN(r, 1); err == nil {
			address, err = readN(r, int(length[0]))
		}
	default:
		return 0, "", "", errNotSocks5
	}
	if err != nil {
		return 0, "", "", err
	}
	if ip, ok := netip.AddrFromSlice(address); ok && head[3] != socks5HostName {
		host = ip.Unmap().String()
	} else if host = config.SiteName(string(address)); !isHostName(host) {
		return 0, "", "", errNotSocks5
	}
	number, err := readN(r, 2)
	if err != nil || binary.BigEndian.Uint16(number) == 0 {
		return 0, "", "", errNotSocks5
	}
	return head[1], host, strconv.Itoa(int(binary.BigEndian.Uint16(number))), nil
}

// isHostName says whether name is a host name: letters, digits, dashes,
// underscores and dots, and at least one character.
func isHostName(name string) bool {
	if name == "" {
		return false
	}
	for _, c := range []byte(name) {
		letter := c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
		if !letter && c != '-' && c != '.' && c != '_' {
			return false
		}
	}
	return true
}

// readN reads exactly n bytes from r.
func readN(r *bufio.Reader, n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}
