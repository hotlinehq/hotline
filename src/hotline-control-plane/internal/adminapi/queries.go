package adminapi

import (
	"context"
	"net/http"
	"time"

	"hotline-control-plane/internal/observability"
	"hotline-control-plane/internal/operation"
)

// Observability answers questions about what the proxies did, from an
// observability source.
type Observability interface {
	Answer(ctx context.Context, question observability.Question) ([]observability.Series, error)
}

func (a api) RunQuery(ctx context.Context, request RunQueryRequest) (QueryAnswer, error) {
	query := request.Body
	question := observability.Question{
		Measure: observability.Measure(query.Measure), ServiceInstanceIDs: query.ServiceInstanceIds,
		From: query.From, Until: query.Until, Step: time.Duration(query.StepSeconds) * time.Second,
	}
	if err := question.Check(); err != nil {
		return QueryAnswer{}, refused(err)
	}
	if a.observability == nil {
		return QueryAnswer{}, &operation.ProblemError{Status: http.StatusConflict, Detail: "the organization has no observability source"}
	}
	answer, err := a.observability.Answer(ctx, question)
	if err != nil {
		a.logger.WarnContext(ctx, "observability source did not answer", "error", err.Error())
		return QueryAnswer{}, &operation.ProblemError{Status: http.StatusBadGateway, Detail: "the observability source did not answer"}
	}
	return QueryAnswer{Series: each(answer, func(series observability.Series) ProxySeries {
		return ProxySeries{ServiceInstanceID: series.ServiceInstanceID, Points: each(series.Points, func(point observability.Point) Point {
			return Point{At: point.At, Value: point.Value}
		})}
	})}, nil
}
