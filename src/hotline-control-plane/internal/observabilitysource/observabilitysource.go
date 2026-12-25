// Package observabilitysource keeps each organization's observability source,
// tests it before it is saved, and asks it the questions of package
// observability.
package observabilitysource

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"uuid"

	"hotline-control-plane/internal/observability"
	"hotline-control-plane/internal/secrets"
)

// What saving and asking a source is refused with, next to the errors of
// package observability. A part that fails its test comes as an
// observability.PartError around ErrUnreachable or ErrRefusedToken.
var (
	ErrNoSource     = errors.New("the organization has no observability source")
	ErrNoKey        = errors.New("there is no key to keep or read the token of an observability source with: whoever runs Hotline has to start it with --secrets-key-file")
	ErrUnreachable  = errors.New("nothing answers at this address as this part of an observability source does")
	ErrRefusedToken = errors.New("it refuses the user and token")
	// ErrNoAdapter is for a source that is saved, but that no adapter can ask
	// yet: Grafana Cloud's and the others come in later steps.
	ErrNoAdapter = errors.New("no adapter can ask this observability source yet")
)

const (
	// longest is how long one call to a source may take, and largest how much
	// of its answer is read.
	longest = 10 * time.Second
	largest = 1 << 20
	// keptAs is the name of the source's secret: the whole source and its
	// token, as there is one an organization.
	keptAs = "observability source"
)

// Secrets keeps the sources, encrypted.
type Secrets interface {
	HasKey() bool
	Save(ctx context.Context, by, organization uuid.UUID, name, text string) error
	Read(ctx context.Context, organization uuid.UUID, name string) (string, error)
}

// Answerer is an adapter: it answers questions from one source.
type Answerer interface {
	Answer(ctx context.Context, question observability.Question) ([]observability.Series, error)
}

// Sources are the observability sources of all organizations.
type Sources struct {
	secrets Secrets
	client  *http.Client
	now     func() time.Time
	logger  *slog.Logger
	// inMemory, when set, is the source of each organization that saved none.
	inMemory *inMemory
}

type inMemory struct {
	pushAddress string
	answerer    Answerer
}

// New makes Sources that test a source as transport connects. An admin of any
// organization says where to, so it must not reach our own network.
func New(secrets Secrets, transport http.RoundTripper, now func() time.Time, logger *slog.Logger) *Sources {
	client := &http.Client{
		Transport: transport, Timeout: longest,
		// Where a source leads on to was not checked, and we send it a token.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &Sources{secrets: secrets, client: client, now: now, logger: logger}
}

// WithInMemory gives each organization that saved no source one kept in
// memory, that takes OTLP at pushAddress and answers as answerer does: for a
// demo or tests only (Peter, 2026-12-24, Q62).
func (s *Sources) WithInMemory(pushAddress string, answerer Answerer) *Sources {
	s.inMemory = &inMemory{pushAddress, answerer}
	return s
}

// kept is a source as its secret keeps it.
type kept struct {
	PushAddress string    `json:"pushAddress"`
	Metrics     part      `json:"metrics"`
	Logs        part      `json:"logs"`
	Traces      part      `json:"traces"`
	Token       string    `json:"token"`
	SavedBy     uuid.UUID `json:"savedBy"`
	SavedAt     time.Time `json:"savedAt"`
}

type part struct {
	Address string `json:"address"`
	User    string `json:"user"`
}

// Save keeps the source of an organization in place of the one before, once
// each part answered a small question with the user and the token (Q69). An
// empty answer will do.
func (s *Sources) Save(ctx context.Context, by, organization uuid.UUID, source observability.Source, token string) error {
	if err := source.Check(token); err != nil {
		return err
	}
	if !s.secrets.HasKey() {
		return ErrNoKey
	}
	for _, test := range []struct {
		name string
		part observability.Part
		path string
	}{
		// Each asks for little: a number, and the names of labels or tags.
		{"metrics", source.Metrics, "/api/v1/query?query=vector(1)"},
		{"logs", source.Logs, "/loki/api/v1/labels"},
		{"traces", source.Traces, "/api/search/tags"},
	} {
		if err := s.test(ctx, test.part, test.path, token); err != nil {
			s.logger.WarnContext(ctx, "observability source did not pass its test", "organization.id", organization.String(), "part", test.name, "error", err.Error())
			// The user learns only which of the two it was.
			if !errors.Is(err, ErrRefusedToken) {
				err = ErrUnreachable
			}
			return &observability.PartError{Part: test.name, Err: err}
		}
	}
	// Texts, an ID and a time always make JSON.
	text, _ := json.Marshal(kept{
		PushAddress: source.PushAddress, Token: token, SavedBy: by, SavedAt: s.now(),
		Metrics: part(source.Metrics), Logs: part(source.Logs), Traces: part(source.Traces),
	})
	return s.secrets.Save(ctx, by, organization, keptAs, string(text))
}

// test asks one part a small question, and says how it went in words for the
// user. The reason goes to the log only, as it may tell of a network the
// admin should not learn about.
func (s *Sources) test(ctx context.Context, p observability.Part, path, token string) error {
	// Check took only addresses that parse, and so does each with the path.
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(p.Address, "/")+path, http.NoBody)
	logIn(request, p.User, token)
	response, err := s.client.Do(request)
	if err != nil {
		return fmt.Errorf("%w (%s)", ErrUnreachable, err.Error())
	}
	// An answer that stops short, or stalls until the time is up, is no answer.
	_, read := io.Copy(io.Discard, io.LimitReader(response.Body, largest))
	_ = response.Body.Close()
	switch {
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		return ErrRefusedToken
	case response.StatusCode/100 != 2:
		return fmt.Errorf("%w (status %d)", ErrUnreachable, response.StatusCode)
	case read != nil:
		return fmt.Errorf("%w (%s)", ErrUnreachable, read.Error())
	}
	return nil
}

// logIn puts the user and token on a request as Grafana's backends take them:
// a user with a password, or the token alone.
func logIn(request *http.Request, user, token string) {
	if user == "" {
		request.Header.Set("Authorization", "Bearer "+token)
		return
	}
	request.SetBasicAuth(user, token)
}

// Source is the organization's source, without its token, and when it was
// saved. It is ErrNoSource when there is none. The one in memory is not
// among them: see InMemory.
func (s *Sources) Source(ctx context.Context, organization uuid.UUID) (observability.Source, time.Time, error) {
	saved, err := s.read(ctx, organization)
	if err != nil {
		return observability.Source{}, time.Time{}, err
	}
	return observability.Source{
		PushAddress: saved.PushAddress,
		Metrics:     observability.Part(saved.Metrics), Logs: observability.Part(saved.Logs), Traces: observability.Part(saved.Traces),
	}, saved.SavedAt, nil
}

// InMemory is where the source in memory takes OTLP, when there is one: it
// stands in for the source of each organization that has none.
func (s *Sources) InMemory() (pushAddress string, isThere bool) {
	if s.inMemory == nil {
		return "", false
	}
	return s.inMemory.pushAddress, true
}

// PushAddress is where the proxies of an organization send their telemetry:
// to its source, or else to the one in memory. It is "" when there is neither.
func (s *Sources) PushAddress(ctx context.Context, organization uuid.UUID) (string, error) {
	saved, err := s.read(ctx, organization)
	if s.standsIn(err) {
		return s.inMemory.pushAddress, nil
	}
	if errors.Is(err, ErrNoSource) {
		return "", nil
	}
	return saved.PushAddress, err
}

// standsIn says whether the source in memory is the organization's, as reading
// its own failed with err: there is one in memory, and none to read.
func (s *Sources) standsIn(err error) bool { return IsNone(err) && s.inMemory != nil }

// IsNone says whether an error of Source means the organization has no
// source to read: none was saved, or there is no key to read one with.
func IsNone(err error) bool { return errors.Is(err, ErrNoSource) || errors.Is(err, ErrNoKey) }

func (s *Sources) read(ctx context.Context, organization uuid.UUID) (kept, error) {
	if !s.secrets.HasKey() {
		return kept{}, ErrNoKey
	}
	text, err := s.secrets.Read(ctx, organization, keptAs)
	if errors.Is(err, secrets.ErrNotFound) {
		return kept{}, ErrNoSource
	}
	if err != nil {
		return kept{}, err
	}
	var saved kept
	if err := json.Unmarshal([]byte(text), &saved); err != nil {
		return kept{}, err
	}
	return saved, nil
}

// Answer asks the organization's own source a question that passed Check.
func (s *Sources) Answer(ctx context.Context, organization uuid.UUID, question observability.Question) ([]observability.Series, error) {
	_, err := s.read(ctx, organization)
	if s.standsIn(err) {
		return s.inMemory.answerer.Answer(ctx, question)
	}
	if err != nil {
		return nil, err
	}
	return nil, ErrNoAdapter
}
