// Package backendapis is the adapter for an observability source whose parts
// speak the HTTP APIs of Prometheus, Loki and Tempo: Grafana Cloud, and
// self-hosted Prometheus or Mimir, Loki and Tempo. It tests a source before it
// is saved, and asks its metrics the questions of package observability.
package backendapis

import (
	"cmp"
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
// once. The point of a step is the measure at its end, so the range starts a
// step after the question does.
func (c *Client) Answer(ctx context.Context, question observability.Question) ([]observability.Series, error) {
	form := url.Values{
		"query": {queryOf(question.Measure.Reads(), question.ServiceInstanceIDs, question.Step)},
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
	answer, err := seriesIn(body, question.Step, question.Measure.Reads().SplitBy)
	if err != nil {
		return nil, &observability.PartError{Part: "metrics", Err: err}
	}
	// In the question's order, as observability says, and the lines of a
	// proxy by their labels, so the same answer comes in the same order.
	order := make(map[string]int, len(question.ServiceInstanceIDs))
	for n, id := range question.ServiceInstanceIDs {
		order[id] = n
	}
	slices.SortFunc(answer, func(a, b observability.Series) int {
		return cmp.Or(order[a.ServiceInstanceID]-order[b.ServiceInstanceID], cmp.Compare(fmt.Sprint(a.Labels), fmt.Sprint(b.Labels)))
	})
	return answer, nil
}

// query is the requests a second of each proxy, as the first chart asks.
func query(ids []string) string {
	return queryOf(observability.RequestsPerSecond.Reads(), ids, time.Minute)
}

// queryOf is the query of a measure for some proxies, a point a step.
//
// A point a minute reads the last sends before it: the growth of a counter
// between the last two counts, so a point is the minute before it, as
// observability.Point says, and not an average of several, and a proxy whose
// last count is not fresh has none. The first minute of a series has no
// growth, as there is no count before it. A gauge's point is the highest or
// lowest it sent in the minute and a half before, so a send a little late is
// not missed. A wider step reads all the sends inside it.
//
// Ids are found as they are written, whatever signs they have.
//
// A backend writes the OpenTelemetry names its own way (decision 51): every
// name with dots or with underscores, a counter with _total or without, and
// a unit with its suffix, such as _seconds, or without. The query works out
// each spelling on its own and keeps the first that has a proxy's line, so a
// backend that has two spellings of one proxy at once counts it once. Each
// proxy is answered as service_instance_id, and each label it is split by
// with underscores too.
func queryOf(reading observability.Reading, ids []string, step time.Duration) string {
	quoted := make([]string, len(ids))
	for n, id := range ids {
		quoted[n] = regexp.QuoteMeta(id)
	}
	// Go quotes a text as PromQL reads it.
	pattern := strconv.Quote(strings.Join(quoted, "|"))
	by := []string{underscored(instanceID)}
	for _, label := range reading.SplitBy {
		by = append(by, underscored(label))
	}
	var each []string
	for _, keepsDots := range []bool{false, true} {
		spell := func(name string) string {
			if keepsDots {
				return name
			}
			return underscored(name)
		}
		label := underscored(instanceID)
		if keepsDots {
			label = strconv.Quote(instanceID)
		}
		// renamed gives the labels of a backend that keeps dots the names
		// with underscores, which the sums are by.
		renamed := func(expression string) string {
			if !keepsDots {
				return expression
			}
			for _, name := range append([]string{instanceID}, reading.SplitBy...) {
				expression = "label_replace(" + expression + `, "` + underscored(name) + `", "$1", ` + strconv.Quote(name) + `, "(.*)")`
			}
			return expression
		}
		for _, name := range namesOf(spell(reading.Metric), reading) {
			selector := "{__name__=" + strconv.Quote(name) + ", " + label + "=~" + pattern + "}"
			each = append(each, worked(reading.Way, selector, step, by, renamed, strings.HasSuffix(name, "_bucket")))
		}
	}
	// Each line has one series in each spelling, and or keeps the first.
	return strings.Join(each, " or ")
}

// namesOf are the spellings a backend may give a metric: with its unit's
// suffix or without, then for a counter with _total or without, and for a
// histogram as it is, a native one, or in buckets, a classic one.
func namesOf(metric string, reading observability.Reading) []string {
	bases := []string{metric}
	if suffix := unitSuffix(reading.Unit); suffix != "" {
		bases = []string{metric + suffix, metric}
	}
	var names []string
	for _, base := range bases {
		switch reading.Way {
		case observability.PerSecond, observability.Count:
			names = append(names, base+"_total", base)
		case observability.Slowest5Percent:
			names = append(names, base, base+"_bucket")
		default:
			names = append(names, base)
		}
	}
	return names
}

// unitSuffix is the suffix backends add for a unit of the measures.
func unitSuffix(unit string) string {
	switch unit {
	case "s":
		return "_seconds"
	case "By":
		return "_bytes"
	}
	return ""
}

// worked is the PromQL of one spelling: the measure of each line in each step,
// summed or picked over the attributes the measure is not split by.
func worked(way observability.Way, selector string, step time.Duration, by []string, renamed func(string) string, buckets bool) string {
	window, perMinute := "["+promDuration(step)+"]", step == time.Minute
	fresh := " and (time() - timestamp(" + selector + ") < " + fresh + ")"
	growth := "rate(" + selector + window + ")"
	if perMinute {
		growth = "irate(" + selector + "[" + lookBack + "])" + fresh
	}
	gauge := selector + window
	if perMinute {
		gauge = selector + "[90s]"
	}
	sumBy := "sum by (" + strings.Join(by, ", ") + ")"
	switch way {
	case observability.Count:
		count := "increase(" + selector + window + ")"
		if perMinute {
			count = "irate(" + selector + "[" + lookBack + "]) * 60" + fresh
		}
		return sumBy + " (" + renamed(count) + ")"
	case observability.Highest:
		return "max by (" + strings.Join(by, ", ") + ") (" + renamed("max_over_time("+gauge+")") + ")"
	case observability.HighestSum:
		// The kinds are added up at each minute's last values first, so the
		// highest of a wider step is a total the proxy held at once.
		total := sumBy + " (" + renamed("last_over_time("+selector+"[90s])") + ")"
		if perMinute {
			return total
		}
		return "max_over_time((" + total + ")" + "[" + promDuration(step) + ":1m])"
	case observability.NewestTime:
		// timestamp is the time of the newest point of the five minutes
		// before; a wider step takes the newest of its minutes.
		newest := "max by (" + strings.Join(by, ", ") + ") (" + renamed("timestamp("+selector+")") + ")"
		if perMinute {
			return newest
		}
		return "max_over_time((" + newest + ")[" + promDuration(step) + ":1m])"
	case observability.Lowest:
		return "min by (" + strings.Join(by, ", ") + ") (" + renamed("min_over_time("+gauge+")") + ")"
	case observability.Slowest5Percent:
		rates := "rate(" + selector + window + ")"
		if perMinute {
			// As a growth: from the last two sends, of a proxy still sending.
			rates = "irate(" + selector + "[" + lookBack + "])" + fresh
		}
		if buckets {
			return "histogram_quantile(0.95, sum by (le, " + strings.Join(by, ", ") + ") (" + renamed(rates) + "))"
		}
		return "histogram_quantile(0.95, " + sumBy + " (" + renamed(rates) + "))"
	default:
		return sumBy + " (" + renamed(growth) + ")"
	}
}

// promDuration writes a step of whole minutes as PromQL does.
func promDuration(step time.Duration) string {
	return strconv.Itoa(int(step.Minutes())) + "m"
}

// The OpenTelemetry name of the attribute that tells one proxy from another.
const instanceID = "service.instance.id"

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
			// Metric has the labels of a series: service_instance_id, and
			// those the measure is split by.
			Metric map[string]string `json:"metric"`
			// Values are each a time in seconds and a number as text.
			Values [][2]any `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

// seriesIn reads the series of an answer, each point at the start of the
// step it measures, with the labels the measure is split by. A step without a number has no point. An answer that
// is not a matrix of numbers is ErrUnreachable, with the reason.
func seriesIn(body []byte, step time.Duration, splitBy []string) ([]observability.Series, error) {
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
		for _, label := range splitBy {
			if series.Labels == nil {
				series.Labels = map[string]string{}
			}
			series.Labels[label] = result.Metric[underscored(label)]
		}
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
