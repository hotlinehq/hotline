package adminapi

import (
	"context"
	"log/slog"
	"net/http"

	"hotline-control-plane/internal/operation"
)

// Handler serves the admin API. What an operation cannot do goes to the
// log. ready says why calls cannot be taken now, if they cannot.
func Handler(ready func(context.Context) error, logger *slog.Logger) http.Handler {
	return operation.Handler(Routes(api{ready, logger}), logger)
}

// api does the operations of the admin API. It turns what a request holds
// into our own domain's types and back: no generated type leaves this
// package (Peter, 2026-12-21).
type api struct {
	ready  func(context.Context) error
	logger *slog.Logger
}

func (api) GetLiveness(context.Context, GetLivenessRequest) (Health, error) {
	return Health{Status: Ok}, nil
}

func (a api) GetReadiness(ctx context.Context, _ GetReadinessRequest) (Health, error) {
	if err := a.ready(ctx); err != nil {
		a.logger.WarnContext(ctx, "hotline control plane is not ready", "error", err.Error())
		return Health{}, &operation.ProblemError{Status: http.StatusServiceUnavailable, Detail: "not ready: the log says why"}
	}
	return Health{Status: Ok}, nil
}
