package adminapi

import (
	"context"
	"log/slog"
	"net/http"

	"hotline-control-plane/internal/operation"
)

// Handler serves the admin API. What an operation cannot do goes to the
// log.
func Handler(logger *slog.Logger) http.Handler {
	return operation.Handler(Routes(api{}), logger)
}

// api does the operations of the admin API. It turns what a request holds
// into our own domain's types and back: no generated type leaves this
// package (Peter, 2026-12-21).
type api struct{}

func (api) GetLiveness(context.Context, GetLivenessRequest) (Liveness, error) {
	return Liveness{Status: Ok}, nil
}
