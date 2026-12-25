package adminapi

import (
	"context"
	"errors"

	"hotline-control-plane/internal/observability"
)

func (a api) GetObservabilitySource(ctx context.Context, _ GetObservabilitySourceRequest) (ObservabilitySource, error) {
	source, err := a.sources.Source(ctx, organizationIn(ctx))
	if err != nil {
		return ObservabilitySource{}, refused(err)
	}
	shown := ObservabilitySource{
		PushAddress: source.PushAddress, InMemory: source.InMemory,
		Metrics: SourcePart(source.Metrics), Logs: SourcePart(source.Logs), Traces: SourcePart(source.Traces),
	}
	if !source.InMemory {
		shown.SavedAt = &source.SavedAt
	}
	return shown, nil
}

func (a api) SaveObservabilitySource(ctx context.Context, request SaveObservabilitySourceRequest) error {
	body := request.Body
	source := observability.Source{
		Organization: organizationIn(ctx), PushAddress: body.PushAddress,
		Metrics: observability.Part(body.Metrics), Logs: observability.Part(body.Logs), Traces: observability.Part(body.Traces),
	}
	if err := a.sources.Save(ctx, callerOf(ctx).User, source, body.Token); err != nil {
		return sourceRefused(err)
	}
	a.logDone(ctx, "observability source saved", callerOf(ctx).User, "observability_source.push_address", source.PushAddress)
	return nil
}

// sourceRefused says which part of a source is wrong: its address when it
// did not pass its test.
func sourceRefused(err error) error {
	wrong, isPart := errors.AsType[*observability.PartError](err)
	if !isPart {
		return refused(err)
	}
	if errors.Is(err, observability.ErrUser) {
		return brokenRule("body."+wrong.Part+".user", err)
	}
	return brokenRule("body."+wrong.Part+".address", err)
}
