package adminapi

import (
	"context"
	"uuid"

	"hotline-control-plane/internal/proxyconfigs"
)

func (a api) ListCollectors(ctx context.Context, _ ListCollectorsRequest) (CollectorList, error) {
	parts, err := a.configs.Parts(ctx, organizationIn(ctx), proxyconfigs.Collector)
	return CollectorList{Collectors: each(parts, collectorOf)}, err
}

func (a api) CreateCollector(ctx context.Context, request CreateCollectorRequest) (Collector, error) {
	part, err := a.configs.CreatePart(ctx, byOf(ctx), organizationIn(ctx), proxyconfigs.Collector, request.Body.Name, request.Body.Settings)
	return collectorOf(part), a.savedPart(ctx, part, err)
}

func (a api) GetCollector(ctx context.Context, request GetCollectorRequest) (Collector, error) {
	part, err := a.configs.GetPart(ctx, organizationIn(ctx), proxyconfigs.Collector, request.CollectorID)
	return collectorOf(part), refused(err)
}

func (a api) ChangeCollector(ctx context.Context, request ChangeCollectorRequest) (Collector, error) {
	body := request.Body
	part, err := a.configs.ChangePart(ctx, byOf(ctx), organizationIn(ctx), proxyconfigs.Collector, request.CollectorID, body.Version, body.Name, body.Settings)
	return collectorOf(part), a.savedPart(ctx, part, err)
}

func (a api) DeleteCollector(ctx context.Context, request DeleteCollectorRequest) error {
	return a.deletedPart(ctx, proxyconfigs.Collector, request.CollectorID)
}

func (a api) ListCertificates(ctx context.Context, _ ListCertificatesRequest) (CertificateList, error) {
	parts, err := a.configs.Parts(ctx, organizationIn(ctx), proxyconfigs.Certificate)
	return CertificateList{Certificates: each(parts, certificateOf)}, err
}

func (a api) CreateCertificate(ctx context.Context, request CreateCertificateRequest) (Certificate, error) {
	part, err := a.configs.CreatePart(ctx, byOf(ctx), organizationIn(ctx), proxyconfigs.Certificate, request.Body.Name, certificateSettings(request.Body.Settings))
	return certificateOf(part), a.savedPart(ctx, part, err)
}

func (a api) GetCertificate(ctx context.Context, request GetCertificateRequest) (Certificate, error) {
	part, err := a.configs.GetPart(ctx, organizationIn(ctx), proxyconfigs.Certificate, request.CertificateID)
	return certificateOf(part), refused(err)
}

func (a api) ChangeCertificate(ctx context.Context, request ChangeCertificateRequest) (Certificate, error) {
	body := request.Body
	part, err := a.configs.ChangePart(ctx, byOf(ctx), organizationIn(ctx), proxyconfigs.Certificate, request.CertificateID, body.Version, body.Name, certificateSettings(body.Settings))
	return certificateOf(part), a.savedPart(ctx, part, err)
}

func (a api) DeleteCertificate(ctx context.Context, request DeleteCertificateRequest) error {
	return a.deletedPart(ctx, proxyconfigs.Certificate, request.CertificateID)
}

func (a api) savedPart(ctx context.Context, saved proxyconfigs.Part, err error) error {
	if err != nil {
		return refused(err)
	}
	a.logDone(ctx, string(saved.Kind)+" saved", byOf(ctx), string(saved.Kind)+".id", saved.ID.String(), string(saved.Kind)+".version", saved.Version)
	return nil
}

func (a api) deletedPart(ctx context.Context, kind proxyconfigs.Kind, id uuid.UUID) error {
	if err := a.configs.DeletePart(ctx, byOf(ctx), organizationIn(ctx), kind, id); err != nil {
		return refused(err)
	}
	a.logDone(ctx, string(kind)+" deleted", byOf(ctx), string(kind)+".id", id.String())
	return nil
}

func collectorOf(part proxyconfigs.Part) Collector {
	return Collector{ID: part.ID, Name: part.Name, Settings: part.Settings, Version: part.Version, ChangedAt: part.ChangedAt}
}

func certificateOf(part proxyconfigs.Part) Certificate {
	cert, _ := part.Settings["cert"].(string)
	key, _ := part.Settings["key"].(string)
	return Certificate{ID: part.ID, Name: part.Name, Settings: CertificateSettings{Cert: cert, Key: key}, Version: part.Version, ChangedAt: part.ChangedAt}
}

func certificateSettings(settings CertificateSettings) map[string]any {
	return map[string]any{"cert": settings.Cert, "key": settings.Key}
}

// named are parts that a proxy config names by their IDs, for a save to fill
// with copies.
func named(ids *[]uuid.UUID) []proxyconfigs.Part {
	var parts []proxyconfigs.Part
	for _, id := range orZero(ids) {
		parts = append(parts, proxyconfigs.Part{ID: id})
	}
	return parts
}
