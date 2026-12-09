package ingress

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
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
	socks5NoSignIn           = 0
	socks5UserNameSignIn     = 2
	socks5NoAcceptableMethod = 0xFF
	// socks5SignInVersion is the version of the sign-in with a user name.
	socks5SignInVersion = 1
	// socks5Connect is the only command taken: reach a host over TCP.
	socks5Connect = 1
	// The kinds of address a request names.
	socks5IPv4     = 1
	socks5HostName = 3
	socks5IPv6     = 4
	// The replies the proxy sends.
	socks5Granted             = 0
	socks5GeneralFailure      = 1
	socks5CommandNotSupported = 7
)

// errNotSocks5 is a greeting that is not usable SOCKS5; errGreetingCut is
// one that ended, or stopped coming, before it was whole.
var (
	errNotSocks5   = errors.New("proxy: the greeting is not usable SOCKS5")
	errGreetingCut = errors.New("proxy: the SOCKS5 greeting ended before it was whole")
)

// socks5Greeting is what an app said in its SOCKS5 greeting: who it
// signed in as, and what it asked for.
type socks5Greeting struct {
	// user is the user name the app signed in with, empty when it did not
	// sign in.
	user string
	// host is a host name or an IP address, and port the port, as text.
	host, port string
}

// serveSocks5 takes the connections of apps that greet a socks5 listener,
// until it is closed.
func (h *Handler) serveSocks5(l net.Listener, li *Listening) {
	h.serveEach(l, func(conn net.Conn) { h.greeted(conn, li) })
}

// greeted serves one connection to a socks5 listener: it reads the app's
// greeting, grants it at once, as CONNECT answers 200 before the proxy
// connects anywhere, and then serves the app's bytes as captured ones are,
// by the port the app asked for (Peter, 2026-12-09).
func (h *Handler) greeted(conn net.Conn, li *Listening) {
	start := h.Clock.Now()
	cfg := h.Config.Load()
	s := li.settings(cfg).Socks5
	// A SOCKS5 connection has no list of ECH outer names to relay: an
	// empty list relays none, so an app offering ECH sees it rejected and
	// retries without.
	src := &source{
		ingress: "socks5", id: s.Integration, passes: s.Passthrough.Passes, relays: relaysNone, reads: s.Reads,
		certificate: li.signer, cfg: cfg,
	}
	h.Catcher.RunConn(callNames(context.Background(), src.ingress, src.id, cfg), "socks5", conn, func() {
		_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
		reader := bufio.NewReaderSize(conn, maxHello)
		// An app that leaves, or the proxy stopping, ends the wait.
		stop := h.Tunnels.Closed.AfterFire(func() { _ = conn.SetReadDeadline(time.Now()) })
		_, err := reader.Peek(1)
		var greeting socks5Greeting
		errorType := ""
		if err == nil {
			greeting, errorType = readSocks5(reader, conn)
		}
		stop()
		if err != nil || stopping(h.Tunnels.Closed.Fired()) {
			// The app left before sending anything, as a check that the
			// proxy is there does, or the proxy stopped while the greeting
			// came: neither is the app's mistake, and neither makes a
			// record.
			_ = conn.Close()
			return
		}
		if greeting.user != "" {
			// As on CONNECT, a user name the config does not know is no
			// integration (Peter, 2026-12-09, Q2). It counts for the
			// records of a greeting that fails after the sign-in too.
			src.id = knownID(greeting.user, cfg)
		}
		src.port, src.fallback = greeting.port, greeting.host
		ctx := callNames(context.Background(), src.ingress, src.id, cfg)
		if errorType != "" {
			h.transparentRecord(ctx, src, conn, start, greeting.host, errorType)
			_ = conn.Close()
			return
		}
		h.serveByPort(ctx, conn, reader, src, start)
	})
}

// stopping says whether the proxy has begun to stop.
func stopping(closed <-chan struct{}) bool {
	select {
	case <-closed:
		return true
	default:
		return false
	}
}

// readSocks5 reads an app's SOCKS5 greeting from r and answers it on w:
// the way to sign in, the sign-in, and the request. It grants a request to
// reach a host over TCP. When the greeting cannot be served it gives the
// error type of its record, with the host when the request named one.
func readSocks5(r *bufio.Reader, w io.Writer) (socks5Greeting, string) {
	var req socks5Greeting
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
	method := byte(socks5NoAcceptableMethod)
	switch {
	case slices.Contains(methods, socks5UserNameSignIn):
		method = socks5UserNameSignIn
	case slices.Contains(methods, socks5NoSignIn):
		method = socks5NoSignIn
	}
	if _, err := w.Write([]byte{socks5Version, method}); err != nil || method == socks5NoAcceptableMethod {
		return req, "socks5_method_unsupported"
	}
	if method == socks5UserNameSignIn {
		if req.user, err = readSignIn(r); err != nil {
			return req, "not_socks5"
		}
		// The password is never checked: the user name only names the
		// integration, so every sign-in succeeds.
		if _, err := w.Write([]byte{socks5SignInVersion, 0}); err != nil {
			return req, "not_socks5"
		}
	}
	command, host, port, err := readRequest(r)
	req.host, req.port = host, port
	reply := byte(socks5Granted)
	switch {
	case errors.Is(err, errGreetingCut):
		return req, "not_socks5"
	case err != nil:
		// A whole request the proxy cannot serve still gets an answer, so
		// the app reports a refusal rather than a dropped connection.
		reply = socks5GeneralFailure
	case command != socks5Connect:
		reply = socks5CommandNotSupported
	}
	// The proxy connects only once the app's bytes say where, so the reply
	// names no address of its own.
	if _, err := w.Write([]byte{socks5Version, reply, 0, socks5IPv4, 0, 0, 0, 0, 0, 0}); err != nil {
		return req, "not_socks5"
	}
	switch reply {
	case socks5GeneralFailure:
		return req, "not_socks5"
	case socks5CommandNotSupported:
		return req, "socks5_command_unsupported"
	}
	return req, ""
}

// readSignIn reads the sign-in with a user name, and gives the user name.
// Its password is read and dropped.
func readSignIn(r *bufio.Reader) (string, error) {
	head, err := readN(r, 2)
	switch {
	case err != nil:
		return "", err
	case head[0] != socks5SignInVersion || head[1] == 0:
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
	switch {
	case err != nil:
		return 0, "", "", err
	case head[0] != socks5Version:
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
	switch {
	case err != nil:
		return 0, "", "", err
	case binary.BigEndian.Uint16(number) == 0:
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

// readN reads exactly n bytes of a greeting from r: errGreetingCut when
// they do not all come.
func readN(r *bufio.Reader, n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return b, fmt.Errorf("%w: %w", errGreetingCut, err)
	}
	return b, nil
}
