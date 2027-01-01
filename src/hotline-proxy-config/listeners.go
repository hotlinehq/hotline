package proxyconfig

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Listener is one port or socket file the proxy opens, with what it does
// with the connections it takes (Peter, 2026-11-13). Without transparent or
// capture it is a forward proxy port: apps send it their calls, over TLS
// with tls set, and open tunnels with connect set.
type Listener struct {
	// Name is the listener's name in the config.
	Name string `reload:"live"`
	// Network is tcp for a port, unix for a socket file; Address is the
	// host and port, or the socket file's path with ~/ already read as the
	// home folder.
	Network string `reload:"live"`
	Address string `reload:"live"`
	// TCP says the listener relays bytes untouched and reads nothing:
	// protocol tcp. Only transparent and capture listeners may.
	TCP bool `reload:"live"`
	// TLS, when set, makes the listener take only TLS.
	TLS *ListenerTLS `reload:"live"`
	// Connect, when set, makes CONNECT an ingress on the listener.
	Connect *Connect `reload:"live"`
	// Transparent, when set, makes the listener take connections a
	// firewall sent to it, which carry no CONNECT.
	Transparent *Transparent `reload:"live"`
	// Capture, when set, makes the listener's socket file the ingress of
	// the macOS capture extension.
	Capture *Capture `reload:"live"`
	// Socks5, when set, makes the listener take apps that greet it in
	// SOCKS5 to reach a host.
	Socks5 *Socks5 `reload:"live"`
}

// URL is the listener's address as the config writes it.
func (l *Listener) URL() string { return l.Network + "://" + l.Address }

// Shape is what a reload cannot change in a running listener, so a new
// listener takes over: the address, the protocol and which parts the
// listener has.
func (l *Listener) Shape() string {
	return fmt.Sprintf("%s tcp=%t tls=%t sign=%t connect=%t transparent=%t capture=%t socks5=%t",
		l.URL(), l.TCP, l.TLS != nil, l.TLS != nil && l.TLS.Sign, l.Connect != nil, l.Transparent != nil, l.Capture != nil, l.Socks5 != nil)
}

// ListenerTLS is the certificate a listener shows apps:
// the pair as it is, or with Sign set, a certificate signed with it for
// whatever name the app calls.
type ListenerTLS struct {
	Cert *Cert `reload:"live"`
	Sign bool  `reload:"live"`
}

// Connect is the CONNECT part of a listener: the certificate authority that signs the
// certificate shown for each vendor host inside a tunnel, and the sites
// relayed untouched.
type Connect struct {
	Authority   *Cert       `reload:"live"`
	Passthrough Passthrough `reload:"live"`
}

// Listener finds a listener by name, nil when there is none.
func (c *Config[S]) Listener(name string) *Listener {
	for _, l := range c.Listeners {
		if l.Name == name {
			return l
		}
	}
	return nil
}

// listenerFile is one entry of the listeners section. Its parts are nodes,
// so that a part written with nothing after it still switches it on.
type listenerFile struct {
	Address     string    `yaml:"address"`
	Protocol    string    `yaml:"protocol"`
	Cert        string    `yaml:"cert"`
	TLS         yaml.Node `yaml:"tls"`
	Connect     yaml.Node `yaml:"connect"`
	Transparent yaml.Node `yaml:"transparent"`
	Capture     yaml.Node `yaml:"capture"`
	Socks5      yaml.Node `yaml:"socks5"`
}

// tlsFile is the tls part of a listener.
type tlsFile struct {
	Cert string `yaml:"cert"`
	Mode string `yaml:"mode"`
}

// connectFile is the connect part of a listener.
type connectFile struct {
	Cert        string   `yaml:"cert"`
	Mode        string   `yaml:"mode"`
	Passthrough []string `yaml:"passthrough"`
}

// transparentFile is the transparent part of a listener.
type transparentFile struct {
	Cert        string   `yaml:"cert"`
	Mode        string   `yaml:"mode"`
	Integration string   `yaml:"integration"`
	Passthrough []string `yaml:"passthrough"`
	ECH         struct {
		Relay []string `yaml:"relay"`
	} `yaml:"ech"`
}

// captureFile is the capture part of a listener.
type captureFile struct {
	Cert        string   `yaml:"cert"`
	Mode        string   `yaml:"mode"`
	Passthrough []string `yaml:"passthrough"`
	// Ports are the ports read as calls; 80 and 443 when left out.
	Ports *[]int `yaml:"ports"`
}

// socks5File is the socks5 part of a listener.
type socks5File struct {
	Cert        string   `yaml:"cert"`
	Mode        string   `yaml:"mode"`
	Integration string   `yaml:"integration"`
	Passthrough []string `yaml:"passthrough"`
	// Ports are the ports read as calls; 80 and 443 when left out.
	Ports *[]int `yaml:"ports"`
}

// part reads a part of a listener into f. It says whether the part is
// written at all: with nothing after it, the part is on with its defaults.
func (l *loader) part(label string, node yaml.Node, f any) bool {
	switch {
	case node.Kind == 0:
		return false
	case node.Kind == yaml.ScalarNode && node.Tag == "!!null":
		return true
	case node.Kind != yaml.MappingNode:
		l.problem("%s: write its settings as key: value, or nothing for the defaults", label)
		return true
	}
	if err := node.Decode(f); err != nil {
		l.problem("%s: %v", label, err)
	}
	known := map[string]bool{}
	t := reflect.TypeOf(f).Elem()
	for i := range t.NumField() {
		known[t.Field(i).Tag.Get("yaml")] = true
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if key := node.Content[i]; !known[key.Value] {
			l.warnings = append(l.warnings, fmt.Sprintf("line %d: field %s is not a setting and is ignored", key.Line, key.Value))
		}
	}
	return true
}

// authority finds the cert a part signs with, its own or the listener's.
func (l *loader) authority(label, own, listener string, c certs) *Cert {
	name := l.named(label, own, listener)
	if name == "" {
		return nil
	}
	return l.signer(label, name, c)
}

// named is the name of the cert a part uses, its own or the listener's.
func (l *loader) named(label, own, listener string) string {
	name := cmp.Or(own, listener)
	if name == "" {
		l.problem("%s needs a cert, as cert: name, on it or on the listener", label)
	}
	return name
}

// listenerTLS reads a tls part: shown as it is unless mode is sign.
func (l *loader) listenerTLS(label string, f tlsFile, listenerCert string, c certs) *ListenerTLS {
	t := &ListenerTLS{Sign: l.choose(label, tlsModeChoice(), f.Mode) == "sign"}
	switch name := l.named(label, f.Cert, listenerCert); {
	case name == "":
	case t.Sign:
		t.Cert = l.signer(label, name, c)
	default:
		t.Cert = l.shown(label, name, "; write mode: sign to sign with it", c)
	}
	return t
}

// signs checks the mode of a part that can only sign.
func (l *loader) signs(label, mode string) {
	switch mode {
	case "", "sign":
	case "serve":
		l.problem("%s always signs a certificate for each site; mode serve is only for tls", label)
	default:
		l.problem("%s: mode must be sign", label)
	}
}

// address reads tcp://host:port or unix://path.
func (l *loader) address(label, address string) (network, rest string) {
	switch {
	case address == "":
		l.problem("%s needs an address, as tcp://host:port or unix://path", label)
	case strings.HasPrefix(address, "tcp://"):
		rest = strings.TrimPrefix(address, "tcp://")
		_, port, err := net.SplitHostPort(rest)
		if err != nil || port == "" {
			l.problem("%s: address %s must be tcp://host:port", label, address)
		} else if !l.portOpens(port) {
			l.problem("%s: address %s needs a port from 0 to 65535, or a service name this machine knows", label, address)
		}
		return "tcp", rest
	case strings.HasPrefix(address, "unix://"):
		return "unix", l.socketPath(label, strings.TrimPrefix(address, "unix://"))
	default:
		l.problem("%s: address %s must start with tcp:// or unix://", label, address)
	}
	return "", ""
}

// ListenAddress reads an address the command line gives, such as the
// admin port's, as a listener's address is read: tcp://host:port, or
// unix://path with ~/ read from HOME as lookupEnv tells it. label names
// the flag in the error.
func ListenAddress(label, address string, lookupEnv func(string) (string, bool)) (network, rest string, err error) {
	l := &loader{machine: &machine{lookupEnv: lookupEnv}}
	network, rest = l.address(label, address)
	var wrong invalid
	if errors.As(errors.Join(l.problems...), &wrong) {
		// The address is not a config's, so the error does not say it is.
		return "", "", fmt.Errorf("%w: %s", ErrWrongAddress, wrong.reason)
	}
	return network, rest, nil
}

// ErrWrongAddress is an address on the command line that cannot be used.
var ErrWrongAddress = errors.New("wrong address")

// portOpens says whether a listen can open port: a number from 0 to
// 65535, or a service name, which only the proxy's machine can look up.
// Away from it, a name is left to the proxy.
func (l *loader) portOpens(port string) bool {
	// A number too long for an int is still a number, and out of range.
	if n, err := strconv.Atoi(port); err == nil || errors.Is(err, strconv.ErrRange) {
		return err == nil && n >= 0 && n <= 65535
	}
	if l.machine == nil {
		return true
	}
	_, err := net.DefaultResolver.LookupPort(context.Background(), "tcp", port)
	return err == nil
}

// socketPath checks a socket file's path: absolute, or in the home folder,
// and short enough for a socket file.
func (l *loader) socketPath(label, path string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if l.machine == nil {
			return l.homeSocketPath(label, path)
		}
		// Without HOME, or with a relative one, the path is relative and
		// refused below.
		home, _ := l.machine.lookupEnv("HOME")
		path = home + "/" + rest
	}
	if !strings.HasPrefix(path, "/") {
		l.problem("%s: a socket file must be an absolute path or start with ~/", label)
		return ""
	}
	if len(path) > maxSocketPath {
		l.problem("%s: the path is longer than %d bytes", label, maxSocketPath)
		return ""
	}
	return path
}

// homeSocketPath checks the path of a socket file in a home folder that
// only the proxy's machine knows, so the path stays as written. With the
// shortest home folder it is the path without its ~.
func (l *loader) homeSocketPath(label, path string) string {
	if len(path)-len("~") > maxSocketPath {
		l.problem("%s: the path is longer than %d bytes", label, maxSocketPath)
		return ""
	}
	return path
}

// listeners reads the listeners section, sorted by name.
func (l *loader) listeners(written map[string]*listenerFile, c certs) []*Listener {
	var all []*Listener
	for _, name := range slices.Sorted(maps.Keys(written)) {
		l.section(func() {
			label := "listener " + name
			f := written[name]
			if f == nil {
				l.problem("%s needs an address, as tcp://host:port or unix://path", label)
				return
			}
			all = append(all, l.listener(label, name, f, c))
		}, "listeners", name)
	}
	return all
}

func (l *loader) listener(label, name string, f *listenerFile, c certs) *Listener {
	li := &Listener{Name: name}
	li.Network, li.Address = l.address(label, f.Address)
	li.TCP = l.choose(label, protocolChoice(), f.Protocol) == "tcp"
	var tlsF tlsFile
	var connectF connectFile
	var transparentF transparentFile
	var captureF captureFile
	hasTLS := l.part(label+": tls", f.TLS, &tlsF)
	hasConnect := l.part(label+": connect", f.Connect, &connectF)
	hasTransparent := l.part(label+": transparent", f.Transparent, &transparentF)
	hasCapture := l.part(label+": capture", f.Capture, &captureF)
	var socks5F socks5File
	hasSocks5 := l.part(label+": socks5", f.Socks5, &socks5F)
	switch {
	case (hasTransparent || hasCapture || hasSocks5) && btoi(hasTLS)+btoi(hasConnect)+btoi(hasTransparent)+btoi(hasCapture)+btoi(hasSocks5) > 1:
		l.problem("%s: transparent, capture and socks5 each need a listener of their own, without tls, connect or another of them", label)
	case li.TCP && !hasTransparent && !hasCapture:
		l.problem("%s: protocol tcp is only for transparent and capture listeners", label)
	case hasTransparent && li.Network == "unix":
		l.problem("%s: transparent needs a tcp:// address, where the firewall sends connections", label)
	case hasCapture && li.Network == "tcp":
		l.problem("%s: capture needs a unix:// socket file, which only the proxy's user and root can open", label)
	}
	if li.TCP {
		if f.Cert != "" || transparentF.Cert != "" || captureF.Cert != "" || captureF.Ports != nil ||
			len(transparentF.Passthrough) > 0 || len(captureF.Passthrough) > 0 || len(transparentF.ECH.Relay) > 0 {
			l.problem("%s: with protocol tcp nothing is read, so cert, ports, passthrough and ech are not settings", label)
		}
		if hasTransparent {
			li.Transparent = &Transparent{Integration: transparentF.Integration}
		}
		if hasCapture {
			li.Capture = &Capture{ByPort{ports: map[string]bool{}}}
		}
		return li
	}
	if f.Cert != "" && !hasTLS && !hasConnect && !hasTransparent && !hasCapture && !hasSocks5 {
		l.warnings = append(l.warnings, label+": cert is not used, since the listener has no tls, connect, transparent, capture or socks5")
	}
	if hasTLS {
		li.TLS = l.listenerTLS(label+": tls", tlsF, f.Cert, c)
	}
	if hasConnect {
		l.signs(label+": connect", connectF.Mode)
		li.Connect = &Connect{
			Authority:   l.authority(label+": connect", connectF.Cert, f.Cert, c),
			Passthrough: l.passthrough(label+": connect", connectF.Passthrough),
		}
	}
	if hasTransparent {
		li.Transparent = l.transparent(label+": transparent", transparentF, f.Cert, c)
	}
	if hasCapture {
		li.Capture = l.capture(label+": capture", captureF, f.Cert, c)
	}
	if hasSocks5 {
		li.Socks5 = l.socks5(label+": socks5", socks5F, f.Cert, c)
	}
	return li
}

func (l *loader) transparent(label string, f transparentFile, listenerCert string, c certs) *Transparent {
	l.signs(label, f.Mode)
	i := &Transparent{
		Integration: f.Integration,
		Authority:   l.authority(label, f.Cert, listenerCert, c),
		Passthrough: l.passthrough(label, f.Passthrough),
		ECHRelay:    l.echRelay(label, f.ECH.Relay),
	}
	return i
}

// echRelay reads the ECH outer names a transparent ingress relays
// untouched, each a host name.
func (l *loader) echRelay(label string, names []string) []string {
	var relay []string
	for _, name := range names {
		if validPattern(name, false) {
			relay = append(relay, SiteName(name))
		} else {
			l.problem("%s: ech.relay %q must be a host name", label, name)
		}
	}
	return relay
}

// capture reads a capture part.
func (l *loader) capture(label string, f captureFile, listenerCert string, c certs) *Capture {
	return &Capture{l.byPort(label, f.Cert, f.Mode, f.Passthrough, f.Ports, listenerCert, c)}
}

// socks5 reads a socks5 part: as a capture part, with the integration of
// apps whose user name names no known one.
func (l *loader) socks5(label string, f socks5File, listenerCert string, c certs) *Socks5 {
	return &Socks5{ByPort: l.byPort(label, f.Cert, f.Mode, f.Passthrough, f.Ports, listenerCert, c), Integration: f.Integration}
}

// byPort reads the settings of a part that handles connections by port:
// the certificate authority, the sites relayed untouched, and the ports
// read as calls, 80 and 443 when left out.
func (l *loader) byPort(label, cert, mode string, passthrough []string, written *[]int, listenerCert string, c certs) ByPort {
	l.signs(label, mode)
	ports := []int{80, 443}
	if written != nil {
		ports = *written
	}
	read := map[string]bool{}
	for _, port := range ports {
		if port < 1 || port > 65535 {
			l.problem("%s: port %d must be from 1 to 65535", label, port)
		}
		read[strconv.Itoa(port)] = true
	}
	return ByPort{
		Authority:   l.authority(label, cert, listenerCert, c),
		Passthrough: l.passthrough(label, passthrough),
		ports:       read,
	}
}

// sameAddresses refuses two listeners on one address.
func (l *loader) sameAddresses(listeners []*Listener) {
	seen := map[string]string{}
	for _, li := range listeners {
		if li.Address == "" {
			continue
		}
		if other, taken := seen[li.URL()]; taken {
			l.problem("%s and listener %s both use the address %s", other, li.Name, li.URL())
			continue
		}
		seen[li.URL()] = "listener " + li.Name
	}
}
