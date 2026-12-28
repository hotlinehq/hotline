package adminapi

import (
	"context"
	"net/http"
	"time"

	"hotline-control-plane/internal/observability"
	"hotline-control-plane/internal/observabilitysource"
	"hotline-control-plane/internal/operation"
)

func (a api) RunQuery(ctx context.Context, request RunQueryRequest) (QueryAnswer, error) {
	query := request.Body
	question := observability.Question{
		Measure: observability.Measure(query.Measure), ServiceInstanceIDs: query.ServiceInstanceIds,
		From: query.From, Until: query.Until, Step: time.Duration(query.StepSeconds) * time.Second,
	}
	if err := question.Check(); err != nil {
		return QueryAnswer{}, refused(err)
	}
	answer, err := a.sources.Answer(ctx, organizationIn(ctx), question)
	if observabilitysource.IsNone(err) {
		return QueryAnswer{}, &operation.ProblemError{Status: http.StatusConflict, Detail: err.Error()}
	}
	if err != nil {
		a.logger.WarnContext(ctx, "observability source did not answer", "error", err.Error())
		return QueryAnswer{}, &operation.ProblemError{Status: http.StatusBadGateway, Detail: "the observability source did not answer"}
	}
	return QueryAnswer{Series: each(answer, func(series observability.Series) ProxySeries {
		return ProxySeries{ServiceInstanceID: series.ServiceInstanceID, Labels: labelsOf(series), Points: each(series.Points, func(point observability.Point) Point {
			return Point{At: point.At, Value: point.Value}
		})}
	})}, nil
}

// labelsOf is what splits a series, left out when nothing does.
func labelsOf(series observability.Series) *map[string]string {
	if len(series.Labels) == 0 {
		return nil
	}
	return &series.Labels
}
