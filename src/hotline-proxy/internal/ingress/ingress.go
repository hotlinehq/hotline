package ingress

import (
	"cmp"
	"encoding/base64"
	"hotline-proxy/internal/config"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Handler serves what comes in on every listener: it finds the ingress and
// the vendor of each call, refuses what it can't serve, and hands each call
// to the services that run and record it.
type Handler struct {
	*Services
	// HostCertificates is how many certificates of each kind a listener
	// that signs keeps.
	HostCertificates uint64
	// Tunnels takes each tunnel once it is set up.
	Tunnels *Tunnels
}

// connects says whether CONNECT is an ingress on the listener, in cfg.
func connects(li *Listening, cfg *config.Config) bool {
	return li != nil && li.settings(cfg).Connect != nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.Calls.Add(1)
	defer h.Calls.Done()
	start := h.Clock.Now()
	// The config this request runs under, from its start to its record.
	cfg := h.Config.Load()
	a := connOf(r)
	var ingress string
	var target *url.URL
	var status int
	id := h.integrationID(r.Header, cfg)
	switch {
	case a != nil && a.Tunnel != nil:
		// The CONNECT carried the ID for every call in its tunnel.
		ingress, id = cmp.Or(a.Tunnel.Ingress, "connect"), a.Tunnel.ID
		target, status = findInTunnel(a.Tunnel, r, a)
	case r.Method == http.MethodConnect && connects(listeningOf(r), cfg):
		h.connect(w, r, start, cfg, listeningOf(r))
		return
	default:
		ingress, target, status = findIngress(r)
	}
	r = r.WithContext(callNames(r.Context(), ingress, id, cfg))
	if ingress != "" {
		defer h.Own.Started(ingress)()
	}
	if status != 0 {
		refuse(w, status)
		h.recordRefused(r, start, cfg, ingress, id, target, status)
		return
	}
	in := arrival{Start: start, Config: cfg, Ingress: ingress, ID: id, Target: target, AppCurve: a.Curve()}
	if a != nil && a.Tunnel != nil {
		in.Process = a.Tunnel.Process.Attributes()
	}
	if from, to, timed := a.HandshakeTime(); timed {
		in.AppTLS = &[2]time.Time{from, to}
	}
	h.serveCall(w, r, in)
}

// findIngress works out which ingress a request used and the vendor address
// it names. A status other than 0 means the proxy refuses the request; the
// address is then whatever part of it the proxy could read, or nil.
func findIngress(r *http.Request) (string, *url.URL, int) {
	switch {
	case r.Method == http.MethodConnect:
		// Not an ingress without listen.connect: the app would encrypt
		// with the vendor itself.
		return "", &url.URL{Host: r.Host}, http.StatusNotImplemented
	case r.URL.IsAbs():
		if r.URL.Scheme != "http" && r.URL.Scheme != "https" || r.URL.Hostname() == "" {
			return "forward_proxy", r.URL, http.StatusBadRequest
		}
		return "forward_proxy", r.URL, 0
	case inPath(r.RequestURI):
		// Only the clean form is used; a squashed slash or an encoded
		// address is refused rather than guessed at.
		lower := strings.ToLower(r.RequestURI)
		if !strings.HasPrefix(lower, "/http://") && !strings.HasPrefix(lower, "/https://") {
			return "url_in_path", nil, http.StatusBadRequest
		}
		target, err := url.Parse(r.RequestURI[1:])
		if err != nil || target.Hostname() == "" {
			return "url_in_path", nil, http.StatusBadRequest
		}
		return "url_in_path", target, 0
	}
	// The Host header ingress: the request names no scheme, so the caller
	// picks one.
	target := &url.URL{Host: r.Host, Path: r.URL.Path, RawPath: r.URL.RawPath, RawQuery: r.URL.RawQuery}
	if target.Hostname() == "" {
		return "host_header", nil, http.StatusBadRequest
	}
	return "host_header", target, 0
}

// inPath says whether a raw request target starts with a vendor address,
// clean or damaged: /http: or /https:, the colon plain or encoded.
func inPath(requestURI string) bool {
	lower := strings.ToLower(requestURI)
	for _, prefix := range []string{"/http:", "/https:", "/http%3a", "/https%3a"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// refuse answers a call the proxy does not forward.
func refuse(w http.ResponseWriter, status int) {
	w.Header().Set("Proxy-Status", "hotline; error=http_request_error")
	w.WriteHeader(status)
}

// An ID that nobody knows is in every record of its call, and a tunnel sends it
// once for all of its calls. A long one would make batches so large that a
// collector refuses them, with the records of other integrations in them. So it
// has as much room as a user name of SOCKS5.
const (
	longestUnknownID = 255
	cutMark          = "…"
)

// integrationID reads the user name from "Proxy-Authorization: Basic".
// Anything else, including a broken or repeated header, counts as no ID. An ID
// that nobody knows is kept for the record alone: the app chooses it, so
// made-up IDs would each be a new series in the proxy's numbers and a new
// chain in its ledger (Peter, 2026-11-17 and 2026-12-24).
func (h *Services) integrationID(header http.Header, cfg *config.Config) string {
	id := sentID(header)
	if asked, asks := h.asks(cfg, id); asks {
		return asked
	}
	if len(id) > longestUnknownID && !cfg.Integration(id).Known {
		return id[:longestUnknownID-len(cutMark)] + cutMark
	}
	return id
}

// sentID is the user name the app sent in "Proxy-Authorization: Basic".
func sentID(h http.Header) string {
	values := h.Values("Proxy-Authorization")
	if len(values) != 1 {
		return ""
	}
	scheme, credentials, _ := strings.Cut(values[0], " ")
	if !strings.EqualFold(scheme, "basic") {
		return ""
	}
	decoded, err := base64.StdEncoding.DecodeString(credentials)
	if err != nil {
		return ""
	}
	id, _, found := strings.Cut(string(decoded), ":")
	if !found {
		return ""
	}
	return id
}
