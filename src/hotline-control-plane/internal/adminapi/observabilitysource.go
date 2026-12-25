package adminapi

import (
	"context"
	"errors"
	"net/http"

	"hotline-control-plane/internal/grafanacloud"
	"hotline-control-plane/internal/observability"
	"hotline-control-plane/internal/operation"
)

func (a api) GetObservabilitySource(ctx context.Context, _ GetObservabilitySourceRequest) (ObservabilitySource, error) {
	source, savedAt, err := a.sources.Source(ctx, organizationIn(ctx))
	if pushAddress, standsIn := a.sources.StandsIn(err); standsIn {
		return ObservabilitySource{PushAddress: pushAddress, InMemory: true}, nil
	}
	if err != nil {
		return ObservabilitySource{}, refused(err)
	}
	return ObservabilitySource{
		PushAddress: source.PushAddress, SavedAt: &savedAt,
		Metrics: ObservabilitySourcePart(source.Metrics), Logs: ObservabilitySourcePart(source.Logs), Traces: ObservabilitySourcePart(source.Traces),
	}, nil
}

func (a api) SaveObservabilitySource(ctx context.Context, request SaveObservabilitySourceRequest) error {
	body := request.Body
	source := observability.Source{
		PushAddress: body.PushAddress,
		Metrics:     observability.Part(body.Metrics), Logs: observability.Part(body.Logs), Traces: observability.Part(body.Traces),
	}
	if err := a.sources.Save(ctx, callerOf(ctx).User, organizationIn(ctx), source, body.Token); err != nil {
		return sourceRefused(err)
	}
	a.logDone(ctx, "observability source saved", callerOf(ctx).User, "observability_source.push_address", source.PushAddress)
	return nil
}

func (a api) LookUpGrafanaCloudStack(ctx context.Context, request LookUpGrafanaCloudStackRequest) (StackSource, error) {
	body := request.Body
	source, err := a.sources.FromGrafanaCloud(ctx, organizationIn(ctx), body.Stack, body.Token)
	switch {
	case errors.Is(err, grafanacloud.ErrStackName), errors.Is(err, grafanacloud.ErrNoStack):
		return StackSource{}, brokenRule("body.stack", err)
	case errors.Is(err, observability.ErrToken), errors.Is(err, grafanacloud.ErrUnknownToken), errors.Is(err, grafanacloud.ErrStacksRead):
		return StackSource{}, brokenRule("body.token", err)
	case err != nil:
		return StackSource{}, &operation.ProblemError{Status: http.StatusBadGateway, Detail: "Grafana Cloud did not answer"}
	}
	return StackSource{
		PushAddress: source.PushAddress,
		Metrics:     ObservabilitySourcePart(source.Metrics), Logs: ObservabilitySourcePart(source.Logs), Traces: ObservabilitySourcePart(source.Traces),
	}, nil
}

// sourceRefused says which part of a source is wrong: its address when it
// did not answer, and the token when it refused it.
func sourceRefused(err error) error {
	wrong, isPart := errors.AsType[*observability.PartError](err)
	if !isPart {
		return refused(err)
	}
	if errors.Is(err, observability.ErrRefusedToken) {
		return brokenRule("body.token", err)
	}
	if errors.Is(err, observability.ErrUser) {
		return brokenRule("body."+wrong.Part+".user", err)
	}
	return brokenRule("body."+wrong.Part+".address", err)
}
