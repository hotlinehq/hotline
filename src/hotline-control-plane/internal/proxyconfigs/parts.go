package proxyconfigs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"uuid"

	"hotline-control-plane/internal/naming"
)

// What OTel storages and certificates refuse. The messages reach API
// clients, so they say "OTel storage", the API's word for a collector.
var (
	ErrPartName       = errors.New("the name of an OTel storage or certificate is 1 to 100 characters on one line")
	ErrPartNameTaken  = errors.New("another one of the organization has this name")
	ErrPartNotFound   = errors.New("no such OTel storage or certificate")
	ErrNoPart         = errors.New("the organization has no such one to use")
	ErrPartInUse      = errors.New("a proxy config uses it: take it out of that config first")
	ErrPartOldVersion = errors.New("somebody changed it in the meantime: look at it, and change that one")
	ErrPartChanged    = errors.New("an OTel storage or certificate it uses changed in the meantime: save it again")
	ErrTooManyParts   = errors.New("an organization has at most 100 OTel storages and 100 certificates: delete one that no config uses")
	ErrCollector      = errors.New("an OTel storage is the otlp section of an exporter, an object with an endpoint")
	ErrCertificate    = errors.New("a certificate is the cert and key files a proxy reads on its machine, as cert and key")
)

// Kind says whether a part is a collector or a certificate.
type Kind string

const (
	// Collector is an OpenTelemetry collector that proxies send records to:
	// the otlp section of an exporter.
	Collector Kind = "collector"
	// Certificate is a certificate and its key, files on the proxy's
	// machine: an entry of the certs section.
	Certificate Kind = "certificate"
)

// word is what people who use the API call a kind: a collector is an OTel
// storage there (decision 57).
func (k Kind) word() string {
	if k == Collector {
		return "OTel storage"
	}
	return string(k)
}

// Part is a collector or a certificate that many proxy configs of an
// organization use (Peter, 2026-12-31, config page Q7). Each version of a
// config keeps a copy of those it uses, as they were then; a change to one
// is a new version of each config that uses it (Q8).
type Part struct {
	// ID is a UUID v7, as everywhere else.
	ID           uuid.UUID `json:"id"`
	Organization uuid.UUID `json:"organization"`
	Kind         Kind      `json:"kind"`
	// Name is only for people, never in a proxy's config file, and one of a
	// kind among those of the same kind in the organization.
	Name string `json:"name"`
	// Settings are a collector's otlp section, or a certificate's cert and
	// key.
	Settings map[string]any `json:"settings"`
	// Version counts from 1 and goes up with each change.
	Version   int       `json:"version"`
	ChangedAt time.Time `json:"changedAt"`
}

// mostParts is how many parts of each kind an organization has. A change to
// one may change every config that uses it at once.
const mostParts = 100

// CreatePart adds a collector or a certificate.
func (p *ProxyConfigs) CreatePart(ctx context.Context, by, organization uuid.UUID, kind Kind, name string, settings map[string]any) (Part, error) {
	part, err := p.checked(Part{ID: uuid.NewV7(), Organization: organization, Kind: kind, Name: name, Settings: settings, Version: 1})
	if err != nil {
		return Part{}, err
	}
	return part, p.store.SavePart(ctx, by, part, nil)
}

// ChangePart changes a collector or a certificate after the version the change
// was made to, which has to be the newest. Each config that uses it gets a new
// version with the new copy at once, so its proxies get it.
func (p *ProxyConfigs) ChangePart(ctx context.Context, by, organization uuid.UUID, kind Kind, id uuid.UUID, changed int, name string, settings map[string]any) (Part, error) {
	part, err := p.checked(Part{ID: id, Organization: organization, Kind: kind, Name: name, Settings: settings, Version: changed + 1})
	if err != nil {
		return Part{}, err
	}
	configs, err := p.store.ProxyConfigs(ctx, organization)
	if err != nil {
		return Part{}, err
	}
	var next []ProxyConfig
	var problems []string
	address := ""
	for _, config := range configs {
		settings, uses := config.Settings.withPart(part)
		if !uses {
			continue
		}
		if address == "" {
			if address, err = p.sourceAddress(ctx, organization); err != nil {
				return Part{}, err
			}
		}
		config.Settings, config.Version, config.SavedAt = settings, config.Version+1, part.ChangedAt
		for _, problem := range settings.problems(address) {
			problems = append(problems, "proxy config “"+config.Name+"”: "+problem)
		}
		next = append(next, config)
	}
	if len(problems) > 0 {
		return Part{}, &SettingsError{problems}
	}
	return part, p.store.SavePart(ctx, by, part, next)
}

// DeletePart deletes a collector or a certificate that no proxy config uses.
func (p *ProxyConfigs) DeletePart(ctx context.Context, by, organization uuid.UUID, kind Kind, id uuid.UUID) error {
	return p.store.DeletePart(ctx, by, organization, kind, id)
}

// Parts are the collectors or the certificates of an organization, in the
// order of their names.
func (p *ProxyConfigs) Parts(ctx context.Context, organization uuid.UUID, kind Kind) ([]Part, error) {
	all, err := p.store.Parts(ctx, organization)
	return slices.DeleteFunc(all, func(part Part) bool { return part.Kind != kind }), err
}

// checked is a part with its name trimmed and the time of the change, or why
// it cannot be saved. A collector's settings are checked in full in each
// config that uses it, as only there is there a whole config file.
func (p *ProxyConfigs) checked(part Part) (Part, error) {
	name, fits := naming.Name(part.Name)
	if !fits {
		return Part{}, ErrPartName
	}
	part.Name = name
	switch part.Kind {
	case Collector:
		if endpoint, _ := part.Settings["endpoint"].(string); endpoint == "" {
			return Part{}, ErrCollector
		}
		if problems := secretsIn("otlp", part.Settings); len(problems) > 0 {
			return Part{}, &SettingsError{problems}
		}
	case Certificate:
		cert, _ := part.Settings["cert"].(string)
		key, _ := part.Settings["key"].(string)
		if len(part.Settings) != 2 || cert == "" || key == "" {
			return Part{}, ErrCertificate
		}
	default:
		return Part{}, ErrPartNotFound
	}
	if length := len(text(part.Settings)); length > mostSettings {
		return Part{}, &SettingsError{[]string{fmt.Sprintf("they have %d bytes, and may have %d", length, mostSettings)}}
	}
	// No finer than a store keeps it.
	part.ChangedAt = p.now().UTC().Truncate(time.Microsecond)
	return part, nil
}

// Check says why a version of a part cannot be saved next to all parts of
// its organization.
func (part Part) Check(all []Part) error {
	before, count := 0, 0
	for _, other := range all {
		switch {
		case other.ID == part.ID && other.Kind != part.Kind:
			return ErrPartNotFound
		case other.ID == part.ID:
			before = other.Version
		case other.Kind == part.Kind:
			count++
		}
	}
	switch {
	case before == 0 && part.Version > 1:
		return ErrPartNotFound
	case before != part.Version-1:
		return ErrPartOldVersion
	case before == 0 && count >= mostParts:
		return ErrTooManyParts
	case slices.ContainsFunc(all, part.sameName):
		return ErrPartNameTaken
	}
	return nil
}

// sameName says whether another part of the same kind has the name of this one.
func (p Part) sameName(other Part) bool {
	return other.ID != p.ID && other.Kind == p.Kind && other.Name == p.Name
}

// CheckDelete says why a part cannot be deleted while these are the newest
// versions of the proxy configs of its organization.
func (part Part) CheckDelete(configs []ProxyConfig) error {
	if slices.ContainsFunc(configs, part.usedBy) {
		return ErrPartInUse
	}
	return nil
}

// CheckChange says why a change of a part cannot be saved with these next
// versions of configs, while all are the newest versions: each config that
// uses it gets a next version, also one that started to in the meantime.
func (part Part) CheckChange(all, next []ProxyConfig) error {
	for _, config := range all {
		if part.usedBy(config) && !slices.ContainsFunc(next, func(other ProxyConfig) bool { return other.ID == config.ID }) {
			return ErrPartChanged
		}
	}
	return nil
}

// usedBy says whether a version of a config uses the part.
func (part Part) usedBy(config ProxyConfig) bool {
	return slices.ContainsFunc(config.Settings.parts(), func(used Part) bool { return used.ID == part.ID })
}

// withPart are the settings with the newer copy of a part, and whether they
// use it at all.
func (s Settings) withPart(part Part) (Settings, bool) {
	place := &s.Collectors
	if part.Kind == Certificate {
		place = &s.Certificates
	}
	at := slices.IndexFunc(*place, func(used Part) bool { return used.ID == part.ID })
	if at < 0 {
		return s, false
	}
	*place = slices.Clone(*place)
	(*place)[at] = part
	return s, true
}

// parts are the copies of all parts the settings use.
func (s Settings) parts() []Part { return slices.Concat(s.Collectors, s.Certificates) }

// withCopies fills each part the settings name by its ID with a copy of it
// as it is now.
func (s Settings) withCopies(all []Part) (Settings, error) {
	fill := func(kind Kind, named []Part) ([]Part, error) {
		var copies []Part
		for _, name := range named {
			at := slices.IndexFunc(all, func(part Part) bool { return part.ID == name.ID && part.Kind == kind })
			if at < 0 {
				return nil, fmt.Errorf("%w: %s %s", ErrNoPart, kind.word(), name.ID)
			}
			if slices.ContainsFunc(copies, func(part Part) bool { return part.ID == name.ID }) {
				return nil, &SettingsError{[]string{fmt.Sprintf("%s “%s” is named twice", kind.word(), all[at].Name)}}
			}
			copies = append(copies, all[at])
		}
		return copies, nil
	}
	var err error
	if s.Collectors, err = fill(Collector, s.Collectors); err != nil {
		return s, err
	}
	s.Certificates, err = fill(Certificate, s.Certificates)
	return s, err
}

// checkCopies says whether the copies of parts in the settings are of the
// newest version of each.
func (s Settings) checkCopies(all []Part) error {
	for _, used := range s.parts() {
		if !slices.ContainsFunc(all, func(part Part) bool { return part.ID == used.ID && part.Version == used.Version }) {
			return ErrPartChanged
		}
	}
	return nil
}

// namesIn writes each problem with the names of the collectors it is about,
// where the rules of the proxy wrote their places in the config file, or the
// endpoint of an exporter that no other exporter's endpoint begins with. A
// certificate is in no problem that the control plane can find: those need
// its files, on the machine of the proxy.
func (s Settings) namesIn(problems []string) []string {
	var endpoints []string
	for _, exporter := range s.file().Exporters {
		otlp, _ := exporter["otlp"].(map[string]any)
		endpoint, _ := otlp["endpoint"].(string)
		endpoints = append(endpoints, endpoint)
	}
	// The telemetry section's problems name its endpoint too, and they are
	// not the collector's.
	otlp, _ := s.file().Telemetry["otlp"].(map[string]any)
	if endpoint, _ := otlp["endpoint"].(string); endpoint != "" {
		endpoints = append(endpoints, endpoint)
	}
	// An endpoint that begins another one could be either in a problem.
	alone := func(endpoint string) bool {
		count := 0
		for _, other := range endpoints {
			if strings.HasPrefix(other, endpoint) {
				count++
			}
		}
		return endpoint != "" && count == 1
	}
	named := slices.Clone(problems)
	for i := range named {
		for at, collector := range s.Collectors {
			name := "OTel storage “" + collector.Name + "”"
			named[i] = strings.ReplaceAll(named[i], fmt.Sprintf("exporters[%d]", len(s.Exporters)+at), name)
			if endpoint, _ := collector.Settings["endpoint"].(string); alone(endpoint) {
				named[i] = strings.ReplaceAll(named[i], "exporter "+endpoint, name)
			}
		}
	}
	return named
}

// GetPart gives a collector or a certificate, or ErrPartNotFound.
func (p *ProxyConfigs) GetPart(ctx context.Context, organization uuid.UUID, kind Kind, id uuid.UUID) (Part, error) {
	all, err := p.Parts(ctx, organization, kind)
	if err != nil {
		return Part{}, err
	}
	at := slices.IndexFunc(all, func(part Part) bool { return part.ID == id })
	if at < 0 {
		return Part{}, ErrPartNotFound
	}
	return all[at], nil
}
