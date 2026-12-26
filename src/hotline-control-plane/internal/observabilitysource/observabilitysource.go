// Package observabilitysource keeps each organization's observability source,
// tests it before it is saved, and asks it the questions of package
// observability.
package observabilitysource

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"time"
	"uuid"

	"hotline-control-plane/internal/backendapis"
	"hotline-control-plane/internal/grafanacloud"
	"hotline-control-plane/internal/observability"
	"hotline-control-plane/internal/secrets"
)

// What saving and asking a source is refused with, next to the errors of
// package observability. A part that fails its test comes as an
// observability.PartError around observability.ErrUnreachable or
// observability.ErrRefusedToken.
var (
	ErrNoSource = errors.New("the organization has no observability source")
	ErrNoKey    = errors.New("there is no key to keep or read the token of an observability source with: whoever runs Hotline has to start it with --secrets-key-file")
)

const (
	// longest is how long one call to a source may take.
	longest = 10 * time.Second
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
	// grafanaCloud is where the API of Grafana Cloud is.
	grafanaCloud string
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
	return &Sources{secrets: secrets, client: client, now: now, logger: logger, grafanaCloud: "https://grafana.com/api"}
}

// WithGrafanaCloudAt looks up stacks of Grafana Cloud at another API: for a
// demo or tests only.
func (s *Sources) WithGrafanaCloudAt(api string) *Sources {
	s.grafanaCloud = api
	return s
}

// WithInMemory gives each organization that saved no source one kept in
// memory, that takes OTLP at pushAddress and answers as answerer does: for a
// demo or tests only (Peter, 2026-12-24, Q62).
func (s *Sources) WithInMemory(pushAddress string, answerer Answerer) *Sources {
	s.inMemory = &inMemory{pushAddress, answerer}
	return s
}

// FromGrafanaCloud is the source of a stack of Grafana Cloud, for an admin to
// look at and save (Q74). The user learns whether the name or the token was
// wrong, or only that Grafana Cloud did not answer, and why goes to the log.
func (s *Sources) FromGrafanaCloud(ctx context.Context, organization uuid.UUID, stack, token string) (observability.Source, error) {
	source, err := grafanacloud.Source(ctx, s.client, s.grafanaCloud, stack, token)
	if err == nil || !errors.Is(err, observability.ErrUnreachable) {
		return source, err
	}
	s.logger.WarnContext(ctx, "Grafana Cloud did not give a stack", "organization.id", organization.String(), "error", err.Error())
	return source, observability.ErrUnreachable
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

// source is what is kept, without its token and who saved it when.
func (k kept) source() observability.Source {
	return observability.Source{
		PushAddress: k.PushAddress,
		Metrics:     observability.Part(k.Metrics), Logs: observability.Part(k.Logs), Traces: observability.Part(k.Traces),
	}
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
	if err := backendapis.New(s.client, source, token).Test(ctx); err != nil {
		failed, _ := errors.AsType[*observability.PartError](err)
		s.logger.WarnContext(ctx, "observability source did not pass its test", "organization.id", organization.String(), "part", failed.Part, "error", err.Error())
		// The user learns only which of the two it was, as the reason may tell
		// of a network the admin should not learn about.
		coarse := observability.ErrUnreachable
		if errors.Is(err, observability.ErrRefusedToken) {
			coarse = observability.ErrRefusedToken
		}
		return &observability.PartError{Part: failed.Part, Err: coarse}
	}
	// Texts, an ID and a time always make JSON.
	text, _ := json.Marshal(kept{
		PushAddress: source.PushAddress, Token: token, SavedBy: by, SavedAt: s.now(),
		Metrics: part(source.Metrics), Logs: part(source.Logs), Traces: part(source.Traces),
	})
	return s.secrets.Save(ctx, by, organization, keptAs, string(text))
}

// Source is the organization's source, without its token, and when it was
// saved. It is ErrNoSource when there is none. The one in memory is not
// among them: see InMemory.
func (s *Sources) Source(ctx context.Context, organization uuid.UUID) (observability.Source, time.Time, error) {
	saved, err := s.read(ctx, organization)
	if err != nil {
		return observability.Source{}, time.Time{}, err
	}
	return saved.source(), saved.SavedAt, nil
}

// StandsIn says whether the source in memory is an organization's, whose own
// source could not be read with err, and where it takes OTLP: it is when there
// is one in memory, and none to read.
func (s *Sources) StandsIn(err error) (pushAddress string, does bool) {
	if s.inMemory == nil || !IsNone(err) {
		return "", false
	}
	return s.inMemory.pushAddress, true
}

// PushAddress is where the proxies of an organization send their telemetry:
// to its source, or else to the one in memory. It is "" when there is neither.
func (s *Sources) PushAddress(ctx context.Context, organization uuid.UUID) (string, error) {
	saved, err := s.read(ctx, organization)
	if address, does := s.StandsIn(err); does {
		return address, nil
	}
	if errors.Is(err, ErrNoSource) {
		return "", nil
	}
	return saved.PushAddress, err
}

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
	saved, err := s.read(ctx, organization)
	if _, does := s.StandsIn(err); does {
		return s.inMemory.answerer.Answer(ctx, question)
	}
	if err != nil {
		return nil, err
	}
	return backendapis.New(s.client, saved.source(), saved.Token).Answer(ctx, question)
}
