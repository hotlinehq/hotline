// Package operation serves the operations of an OpenAPI file. The code that
// oapi-codegen makes from the file, through the templates in this folder,
// states each operation in this package's words: its route, what its request
// holds and the rules the request keeps. This package reads and checks the
// requests, writes the replies, and turns every error into an RFC 9457
// problem. It uses Go's standard library alone (Peter, 2026-12-21).
package operation

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"runtime/debug"
	"strings"
	"time"
)

// Route is one operation: its method and path, as http.ServeMux takes them,
// and what serves a call of it. An error serve gives is the reply, as long as
// serve has not written one.
type Route struct {
	pattern string
	serve   func(w http.ResponseWriter, r *http.Request) error
}

// Reply is the route of an operation that answers with a body: read makes
// the request, run does the work, and its reply is written as JSON with the
// status.
func Reply[Q, R any](pattern string, status int, read func(*http.Request) (Q, error), run func(context.Context, Q) (R, error)) Route {
	return Route{pattern, func(w http.ResponseWriter, r *http.Request) error {
		request, err := read(r)
		if err != nil {
			return err
		}
		reply, err := run(r.Context(), request)
		if err != nil {
			return err
		}
		body, err := json.Marshal(reply)
		if err != nil {
			return fmt.Errorf("the reply is not written as JSON: %w", err)
		}
		write(w, status, "application/json", body)
		return nil
	}}
}

// NamedFile is a file to save under a name.
type NamedFile struct {
	Name    string
	Content []byte
}

// File is the route of an operation that answers with a file, as it is. A browser
// saves it and never shows it.
func File[Q any](pattern string, status int, read func(*http.Request) (Q, error), run func(context.Context, Q) (NamedFile, error)) Route {
	return Route{pattern, func(w http.ResponseWriter, r *http.Request) error {
		request, err := read(r)
		if err != nil {
			return err
		}
		file, err := run(r.Context(), request)
		if err != nil {
			return err
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": file.Name}))
		write(w, status, "application/octet-stream", file.Content)
		return nil
	}}
}

// NoContent is the route of an operation that answers with a 204 and no body.
func NoContent[Q any](pattern string, read func(*http.Request) (Q, error), run func(context.Context, Q) error) Route {
	return Route{pattern, func(w http.ResponseWriter, r *http.Request) error {
		request, err := read(r)
		if err != nil {
			return err
		}
		if err := run(r.Context(), request); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}}
}

// Cookie is the route of an operation that answers with a 204 and a cookie.
func Cookie[Q any](pattern string, read func(*http.Request) (Q, error), run func(context.Context, Q) (*http.Cookie, error)) Route {
	return Route{pattern, func(w http.ResponseWriter, r *http.Request) error {
		request, err := read(r)
		if err != nil {
			return err
		}
		cookie, err := run(r.Context(), request)
		if err != nil {
			return err
		}
		// It takes the place of one that the session's lookup set.
		w.Header().Set("Set-Cookie", cookie.String())
		w.WriteHeader(http.StatusNoContent)
		return nil
	}}
}

// WithSession is a route for callers with a session alone, whose user has the
// role, or any user when it is empty. find looks for the session and checks
// the role before the request is read, may set the session's cookie, and gives
// the context the operation runs in, or the error to answer with.
func WithSession(find func(w http.ResponseWriter, r *http.Request, role string) (context.Context, error), role string, route Route) Route {
	return Route{route.pattern, func(w http.ResponseWriter, r *http.Request) error {
		ctx, err := find(w, r, role)
		if err != nil {
			return err
		}
		return route.serve(w, r.WithContext(ctx))
	}}
}

// WithSessionOrKey is a route for callers with a session, as WithSession has it, and
// for programs with an API key that has the capability. With a key no session
// counts. findKey does with the key what find does with a session.
func WithSessionOrKey(
	findKey func(r *http.Request, key, capability string) (context.Context, error), capability string,
	find func(w http.ResponseWriter, r *http.Request, role string) (context.Context, error), role string, route Route,
) Route {
	withSession := WithSession(find, role, route)
	return Route{route.pattern, func(w http.ResponseWriter, r *http.Request) error {
		key, sent := BearerKey(r)
		if !sent {
			return withSession.serve(w, r)
		}
		ctx, err := findKey(r, key, capability)
		if err != nil {
			return err
		}
		return route.serve(w, r.WithContext(ctx))
	}}
}

// BearerKey gives the API key of a call, sent as "Authorization: Bearer KEY".
// Another kind of Authorization is not for us: a browser sends one to a proxy in
// front that asks for a password.
func BearerKey(r *http.Request) (key string, sent bool) {
	scheme, key, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	return strings.TrimSpace(key), strings.EqualFold(scheme, "Bearer")
}

// longestFile is how long a file may be on its way. The largest of 10 MiB then
// needs a line of 300 kbit/s.
const longestFile = 5 * time.Minute

// WithFileTurn is a route that holds a whole file in memory. take waits for the
// call's turn before the request is read, and gives what ends the turn, or the
// error to answer with. The turn ends when the reply is sent. The file gets more
// time than the server gives other calls.
func WithFileTurn(take func(r *http.Request) (done func(), err error), route Route) Route {
	return Route{route.pattern, func(w http.ResponseWriter, r *http.Request) error {
		done, err := take(r)
		if err != nil {
			return err
		}
		defer done()
		// Only a connection that is none, as in tests, has no deadlines to move.
		connection, end := http.NewResponseController(w), time.Now().Add(longestFile)
		_ = connection.SetReadDeadline(end)
		_ = connection.SetWriteDeadline(end.Add(time.Minute))
		return route.serve(w, r)
	}}
}

// Handler serves the routes. A call that another website had a browser make,
// and that may change something, gets a 403. Every error is an RFC 9457 problem: a *ProblemError
// an operation gives as it is, anything else, a panic too, as a 500 that
// tells the caller nothing and the log everything.
func Handler(routes []Route, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	for _, route := range routes {
		if strings.HasSuffix(route.pattern, "/") {
			// To the mux a last slash means every path below it too. In an
			// OpenAPI file it is a path like any other.
			route.pattern += "{$}"
		}
		mux.HandleFunc(route.pattern, func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if cause := recover(); cause != nil {
					logger.ErrorContext(r.Context(), "operation panicked", "operation", route.pattern, "cause", fmt.Sprint(cause), "stack", string(debug.Stack()))
					writeProblem(w, &ProblemError{Status: http.StatusInternalServerError})
				}
			}()
			err := route.serve(w, r)
			if err == nil {
				return
			}
			if errors.Is(err, context.Canceled) && r.Context().Err() != nil {
				// The caller left, so nothing failed and nobody reads a reply.
				return
			}
			var problem *ProblemError
			if !errors.As(err, &problem) {
				logger.ErrorContext(r.Context(), "operation failed", "operation", route.pattern, "error", err.Error())
				problem = &ProblemError{Status: http.StatusInternalServerError}
			}
			writeProblem(w, problem)
		})
	}
	sameSite := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// What is told to one caller is not kept for another, and a browser
		// takes a reply for nothing but what its content type says.
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if sameSite.Check(r) != nil {
			writeProblem(w, &ProblemError{Status: http.StatusForbidden, Detail: "the call comes from another website"})
			return
		}
		if own, pattern := mux.Handler(r); pattern == "" {
			// The mux's own answer, 404 or 405, is plain text. Its status and
			// headers, such as Allow, stay. It may also send the caller on to
			// the same path without a double slash.
			answer := statusOnly{ResponseWriter: w}
			own.ServeHTTP(&answer, r)
			if answer.status < http.StatusBadRequest {
				w.WriteHeader(answer.status)
				return
			}
			writeProblem(w, &ProblemError{Status: answer.status})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// statusOnly keeps the status a handler answers with and drops its body.
type statusOnly struct {
	http.ResponseWriter

	status int
}

func (s *statusOnly) WriteHeader(status int) { s.status = status }

func (s *statusOnly) Write(body []byte) (int, error) { return len(body), nil }

// write answers with a body. A caller that went away is no error to act on.
func write(w http.ResponseWriter, status int, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
