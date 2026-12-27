// Package backendapis is the adapter for an observability source whose parts
// speak the HTTP APIs of Prometheus, Loki and Tempo: Grafana Cloud, and
// self-hosted Prometheus or Mimir, Loki and Tempo. It tests a source before it
// is saved, and asks its metrics the questions of package observability.
package backendapis

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"hotline-control-plane/internal/observability"
)

// largest is how much of an answer is read: an hour of a page of 500 proxies
// is near a megabyte as Prometheus writes it.
const largest = 4 << 20

// lookBack is how far back Prometheus looks for the two last counts of a
// proxy, whose difference is the rate of the minute. A proxy sends its counts
// once a minute, so a late one is not missed.
const lookBack = "4m"

// fresh is how old the last count of a proxy may be for a minute to have a
// point: a minute and a half, as a proxy sends once a minute, so a proxy
// that stopped has no point in the minutes after, as the source in memory
// has none.
const fresh = "90"

// Client asks one organization's source with its token.
type Client struct {
	http   *http.Client
	source observability.Source
	token  string
}

// New makes the adapter for a source that passed Check, asked through client.
func New(client *http.Client, source observability.Source, token string) *Client {
	return &Client{http: client, source: source, token: token}
}

// Test asks each part a small question with the user and the token (Q69).
// An empty answer will do. A part that fails comes as an
// observability.PartError around ErrUnreachable or ErrRefusedToken, with the
// reason, which is for the log only.
func (c *Client) Test(ctx context.Context) error {
	for _, test := range []struct {
		name string
		part observability.Part
		path string
		// form, when set, is asked as a form.
		form url.Values
	}{
		// Metrics are asked the query of a chart, for a proxy that is none,
		// so a backend that cannot read it fails here and not at every
		// chart; logs and traces the names of labels or tags.
		{"metrics", c.source.Metrics, "/api/v1/query", url.Values{"query": {query([]string{"none"})}}},
		{"logs", c.source.Logs, "/loki/api/v1/labels", nil},
		{"traces", c.source.Traces, "/api/search/tags", nil},
	} {
		// Check took only addresses that parse, and so does each with the path.
		address := strings.TrimSuffix(test.part.Address, "/") + test.path
		request, _ := http.NewRequestWithContext(ctx, http.MethodGet, address, http.NoBody)
		if test.form != nil {
			request, _ = http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(test.form.Encode()))
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if _, err := c.ask(request, test.part.User); err != nil {
			return &observability.PartError{Part: test.name, Err: err}
		}
	}
	return nil
}

// Answer asks Prometheus about all proxies of a question that passed Check at
// once. The point of a minute is the rate at its end, so the range starts a
// step after the question does.
func (c *Client) Answer(ctx context.Context, question observability.Question) ([]observability.Series, error) {
	form := url.Values{
		"query": {query(question.ServiceInstanceIDs)},
		"start": {strconv.FormatInt(question.From.Add(question.Step).Unix(), 10)},
		"end":   {strconv.FormatInt(question.Until.Unix(), 10)},
		"step":  {strconv.Itoa(int(question.Step.Seconds()))},
	}
	// A page of ids is too long for an address, so it goes as a form.
	request, _ := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(c.source.Metrics.Address, "/")+"/api/v1/query_range", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	body, err := c.ask(request, c.source.Metrics.User)
	if err != nil {
		return nil, &observability.PartError{Part: "metrics", Err: err}
	}
	answer, err := seriesIn(body, question.Step)
	if err != nil {
		return nil, &observability.PartError{Part: "metrics", Err: err}
	}
	// In the question's order, as observability says.
	order := make(map[string]int, len(question.ServiceInstanceIDs))
	for n, id := range question.ServiceInstanceIDs {
		order[id] = n
	}
	slices.SortFunc(answer, func(a, b observability.Series) int { return order[a.ServiceInstanceID] - order[b.ServiceInstanceID] })
	return answer, nil
}

// query is the requests a second of each proxy, summed over all attributes
// of its metric http.client.requests. The rate is that between the last two
// counts, so a point is the minute before it, as observability.Point says, and
// not an average of several; a proxy whose last count is not fresh has none.
// The first minute of a series has no rate, as there is no count before it.
// Ids are found as they are written, whatever signs they have.
//
// A backend writes the OpenTelemetry names its own way (decision 51): every
// name with dots or with underscores, and a counter with _total or without. The
// query sums each spelling on its own and keeps the first that has a proxy,
// so a backend that has two spellings of one proxy at once counts it once.
// Each proxy is answered as service_instance_id.
func query(ids []string) string {
	quoted := make([]string, len(ids))
	for n, id := range ids {
		quoted[n] = regexp.QuoteMeta(id)
	}
	// Go quotes a text as PromQL reads it.
	pattern := strconv.Quote(strings.Join(quoted, "|"))
	id := underscored(instanceID)
	var each []string
	for _, keepsDots := range []bool{false, true} {
		metric, label := underscored(requests), id
		if keepsDots {
			metric, label = requests, strconv.Quote(instanceID)
		}
		for _, name := range []string{metric + "_total", metric} {
			counts := "{__name__=" + strconv.Quote(name) + ", " + label + "=~" + pattern + "}"
			rates := "irate(" + counts + "[" + lookBack + "]) and (time() - timestamp(" + counts + ") < " + fresh + ")"
			if keepsDots {
				rates = "label_replace(" + rates + `, "` + id + `", "$1", ` + label + `, "(.*)")`
			}
			each = append(each, "sum by ("+id+") ("+rates+")")
		}
	}
	// Each proxy has one series in each spelling, and or keeps the first.
	return strings.Join(each, " or ")
}

// The OpenTelemetry names the query reads: the proxies' counter, which a
// backend may write with _total, and the attribute that tells one proxy from
// another. A metric with a unit would come with it too, such as _seconds.
const (
	requests   = "http.client.requests"
	instanceID = "service.instance.id"
)

// underscored is a name as most backends write it, with underscores for the
// dots, as Grafana Cloud and Prometheus do by default.
func underscored(name string) string { return strings.ReplaceAll(name, ".", "_") }

// ask sends a request with the user and the token, and gives the answer's
// body. A part that does not answer is ErrUnreachable, with the reason.
func (c *Client) ask(request *http.Request, user string) ([]byte, error) {
	logIn(request, user, c.token)
	response, err := c.http.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w (%s)", observability.ErrUnreachable, err.Error())
	}
	defer func() { _ = response.Body.Close() }()
	// An answer that stops short, or stalls until the time is up, is no answer.
	body, read := io.ReadAll(io.LimitReader(response.Body, largest+1))
	switch {
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("%w (status %d)", observability.ErrRefusedToken, response.StatusCode)
	case response.StatusCode/100 != 2:
		return nil, fmt.Errorf("%w (status %d)", observability.ErrUnreachable, response.StatusCode)
	case read != nil:
		return nil, fmt.Errorf("%w (%s)", observability.ErrUnreachable, read.Error())
	case len(body) > largest:
		return nil, fmt.Errorf("%w (an answer of more than %d bytes)", observability.ErrUnreachable, largest)
	}
	return body, nil
}

// logIn puts the user and token on a request as Grafana's backends take them:
// a user with a password, or the token alone.
func logIn(request *http.Request, user, token string) {
	if user == "" {
		request.Header.Set("Authorization", "Bearer "+token)
		return
	}
	request.SetBasicAuth(user, token)
}

// rangeAnswer is what Prometheus answers a range query with.
type rangeAnswer struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			// Metric has the labels of a series: service_instance_id alone.
			Metric map[string]string `json:"metric"`
			// Values are each a time in seconds and a number as text.
			Values [][2]any `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

// seriesIn reads the series of an answer, each point at the start of the
// step whose rate it is. A step without a number has no point. An answer that
// is not a matrix of numbers is ErrUnreachable, with the reason.
func seriesIn(body []byte, step time.Duration) ([]observability.Series, error) {
	var answer rangeAnswer
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, fmt.Errorf("%w (%s)", observability.ErrUnreachable, err.Error())
	}
	if answer.Status != "success" || answer.Data.ResultType != "matrix" {
		return nil, fmt.Errorf("%w (an answer of %s %s, not a matrix)", observability.ErrUnreachable, answer.Status, answer.Data.ResultType)
	}
	var all []observability.Series
	for _, result := range answer.Data.Result {
		series := observability.Series{ServiceInstanceID: result.Metric[underscored(instanceID)]}
		for _, value := range result.Values {
			at, isTime := value[0].(float64)
			text, isText := value[1].(string)
			number, err := strconv.ParseFloat(text, 64)
			if !isTime || !isText || err != nil {
				return nil, fmt.Errorf("%w (a point that is not a time and a number: %v)", observability.ErrUnreachable, value)
			}
			if !math.IsNaN(number) && !math.IsInf(number, 0) {
				series.Points = append(series.Points, observability.Point{At: time.Unix(int64(at), 0).UTC().Add(-step), Value: number})
			}
		}
		if len(series.Points) > 0 {
			all = append(all, series)
		}
	}
	return all, nil
}
