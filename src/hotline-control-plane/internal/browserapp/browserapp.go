// Package browserapp serves the pages users use the control plane with. Its
// source is in src/hotline-control-plane-app; "make app" builds it into the
// folder dist here, which goes into the program.
package browserapp

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"slices"
	"strings"
)

//go:embed all:dist
var dist embed.FS

// Files are the app as it was built, with no pages when the program was
// built without it.
func Files() fs.FS {
	// It fails only for a name that is no path.
	files, _ := fs.Sub(dist, "dist")
	return files
}

// policy lets the page load nothing from elsewhere, and no other page show
// it inside itself.
const policy = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; connect-src 'self'; frame-src 'self'; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// framePath is the page with the documentation of a spec. The app shows it in a frame,
// and sends it the spec.
const framePath = "/documentation.html"

// framePolicy closes that page off from the app, although it comes from the same
// address: it has no session and no way to the API. What it shows is a vendor's, and
// Redoc, which shows it, is not our code. Redoc writes styles into the page.
const framePolicy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self'; img-src 'self' data:; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox"

// Handler serves the app's files, and leaves the calls of the admin API to
// api. An address that is no file is one of the app's own: it gets the app's
// page, whose script shows what belongs there. A browser without the cookie
// named sessionCookie gets the small page of the login instead, and so do the
// addresses of the login (Peter, 2026-12-22). It only picks the page: whether
// the cookie lets anybody in is up to api.
func Handler(files fs.FS, api http.Handler, sessionCookie string) http.Handler {
	assets := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/livez" || r.URL.Path == "/readyz" || strings.HasPrefix(r.URL.Path, "/api/") ||
			r.Method != http.MethodGet && r.Method != http.MethodHead {
			api.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Security-Policy", policy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "assets" || strings.HasPrefix(name, "assets/") {
			if !isFile(files, name) {
				http.NotFound(w, r)
				return
			}
			// The frame is a stranger to this address, and the scripts are no secret.
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			assets.ServeHTTP(w, r)
			return
		}
		name = "index.html"
		if _, err := r.Cookie(sessionCookie); err != nil || slices.Contains([]string{"/login", "/invitation", "/password"}, r.URL.Path) || strings.HasPrefix(r.URL.Path, "/login/") {
			name = "login.html"
		}
		if r.URL.Path == framePath {
			name = "documentation.html"
			w.Header().Set("Content-Security-Policy", framePolicy)
		}
		if !isFile(files, name) {
			http.Error(w, `This program was built without the browser app. "make app" builds it.`, http.StatusNotFound)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Vary", "Cookie")
		page, _ := fs.ReadFile(files, name)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	})
}

func isFile(files fs.FS, name string) bool {
	info, err := fs.Stat(files, name)
	return err == nil && info.Mode().IsRegular()
}
