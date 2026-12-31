package adminapi

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"uuid"

	"hotline-control-plane/internal/proxyconfigs"
)

func (a api) ListProxyConfigs(ctx context.Context, _ ListProxyConfigsRequest) (ProxyConfigList, error) {
	list, err := a.configs.List(ctx, organizationIn(ctx))
	return ProxyConfigList{ProxyConfigs: each(list, proxyConfigOf)}, err
}

func (a api) CreateProxyConfig(ctx context.Context, request CreateProxyConfigRequest) (ProxyConfig, error) {
	body := request.Body
	created, err := a.configs.Create(ctx, byOf(ctx), organizationIn(ctx), body.Name, orZero(body.Tags), settingsOf(body.Listeners, body.Certs, body.Exporters, body.Telemetry, body.Records, body.Ledger, body.SpecChecks, body.OtelStorageIds, body.CertificateIds, body.TelemetryOtelStorageID))
	return a.savedProxyConfig(ctx, created, err)
}

func (a api) GetProxyConfig(ctx context.Context, request GetProxyConfigRequest) (ProxyConfig, error) {
	found, err := a.configs.Get(ctx, organizationIn(ctx), request.ProxyConfigID)
	return proxyConfigOf(found), refused(err)
}

func (a api) ChangeProxyConfig(ctx context.Context, request ChangeProxyConfigRequest) (ProxyConfig, error) {
	body := request.Body
	changed, err := a.configs.Change(ctx, byOf(ctx), organizationIn(ctx), request.ProxyConfigID, body.Version, body.Name, orZero(body.Tags), settingsOf(body.Listeners, body.Certs, body.Exporters, body.Telemetry, body.Records, body.Ledger, body.SpecChecks, body.OtelStorageIds, body.CertificateIds, body.TelemetryOtelStorageID))
	return a.savedProxyConfig(ctx, changed, err)
}

func (a api) savedProxyConfig(ctx context.Context, saved proxyconfigs.ProxyConfig, err error) (ProxyConfig, error) {
	if err != nil {
		return ProxyConfig{}, refused(err)
	}
	a.logDone(ctx, "proxy config saved", byOf(ctx), "proxy_config.id", saved.ID.String(), "proxy_config.version", saved.Version)
	return proxyConfigOf(saved), nil
}

func (a api) DeleteProxyConfig(ctx context.Context, request DeleteProxyConfigRequest) error {
	if err := a.configs.Delete(ctx, byOf(ctx), organizationIn(ctx), request.ProxyConfigID); err != nil {
		return refused(err)
	}
	a.logDone(ctx, "proxy config deleted", byOf(ctx), "proxy_config.id", request.ProxyConfigID.String())
	return nil
}

func (a api) ListProxyConfigVersions(ctx context.Context, request ListProxyConfigVersionsRequest) (ProxyConfigVersionList, error) {
	versions, err := a.configs.Versions(ctx, organizationIn(ctx), request.ProxyConfigID)
	return ProxyConfigVersionList{Versions: each(versions, proxyConfigOf)}, refused(err)
}

func settingsOf(listeners ProxyListeners, certs *ProxyCerts, exporters []ProxyExporter, telemetry ProxyTelemetry, records *ProxyRecords, ledger *ProxyLedger, specChecks *ProxySpecChecks, collectors, certificates *[]uuid.UUID, telemetryCollector *uuid.UUID) proxyconfigs.Settings {
	return proxyconfigs.Settings{
		Listeners: listeners, Certs: orZero(certs),
		Exporters: each(exporters, func(e ProxyExporter) map[string]any { return e }),
		Telemetry: telemetry,
		Records:   orZero(records), Ledger: orZero(ledger), SpecChecks: orZero(specChecks),
		Collectors: named(collectors), Certificates: named(certificates),
		TelemetryCollector: orZero(telemetryCollector),
	}
}

func proxyConfigOf(c proxyconfigs.ProxyConfig) ProxyConfig {
	reply := ProxyConfig{
		ID: c.ID, Name: c.Name, Tags: c.Tags, Listeners: c.Settings.Listeners,
		Exporters: each(c.Settings.Exporters, func(e map[string]any) ProxyExporter { return e }),
		Version:   c.Version, SavedAt: c.SavedAt,
	}
	if certs := ProxyCerts(c.Settings.Certs); len(certs) > 0 {
		reply.Certs = &certs
	}
	if telemetry := ProxyTelemetry(c.Settings.Telemetry); len(telemetry) > 0 {
		reply.Telemetry = &telemetry
	}
	if records := ProxyRecords(c.Settings.Records); len(records) > 0 {
		reply.Records = &records
	}
	if ledger := ProxyLedger(c.Settings.Ledger); len(ledger) > 0 {
		reply.Ledger = &ledger
	}
	if specChecks := ProxySpecChecks(c.Settings.SpecChecks); len(specChecks) > 0 {
		reply.SpecChecks = &specChecks
	}
	if collectors := each(c.Settings.Collectors, otelStorageOf); len(collectors) > 0 {
		reply.OtelStorages = &collectors
	}
	if certificates := each(c.Settings.Certificates, certificateOf); len(certificates) > 0 {
		reply.Certificates = &certificates
	}
	if c.Settings.TelemetryCollector != uuid.Nil() {
		reply.TelemetryOtelStorageID = &c.Settings.TelemetryCollector
	}
	return reply
}

func (a api) GetProxyConfigRollout(ctx context.Context, request GetProxyConfigRolloutRequest) (ProxyConfigRollout, error) {
	newest, err := a.configs.Get(ctx, organizationIn(ctx), request.ProxyConfigID)
	if err != nil {
		return ProxyConfigRollout{}, refused(err)
	}
	rollout, err := a.proxies.Rollout(ctx, newest.Organization, newest.ID, newest.Version)
	return ProxyConfigRollout{
		Version: newest.Version, SavedAt: newest.SavedAt,
		OnVersion: rollout.On, Taking: rollout.Taking, NotConnected: rollout.NotConnected,
		Failed: mostFirst(rollout.Failed, func(problem string, count int) RolloutProblem {
			return RolloutProblem{Problem: problem, Proxies: count}
		}),
		Programs: mostFirst(rollout.Programs, func(version string, count int) RolloutProgram {
			return RolloutProgram{Version: version, Proxies: count}
		}),
	}, err
}

// mostFirst lists counts by what they count, the most first, and those with
// as many in the order of what they count.
func mostFirst[T any](counts map[string]int, of func(string, int) T) []T {
	names := slices.SortedFunc(maps.Keys(counts), func(a, b string) int { return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a, b)) })
	list := make([]T, len(names))
	for i, name := range names {
		list[i] = of(name, counts[name])
	}
	return list
}
