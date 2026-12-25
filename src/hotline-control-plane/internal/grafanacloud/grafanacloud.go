// Package grafanacloud looks up a stack of Grafana Cloud, to fill in the
// observability source of an organization from the stack's name and a token
// (Peter, 2026-12-24, Q74): the addresses and user numbers of its metrics,
// logs and traces, and where its proxies push to. Package backendapis then
// asks the source as any other.
package grafanacloud

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"hotline-control-plane/internal/observability"
)

// What looking up a stack is refused with, next to observability.ErrToken and
// observability.ErrUnreachable. Each says all there is to know, so it can be
// shown as it is.
var (
	ErrStackName    = errors.New("the name of a stack is the part before .grafana.net: small letters, digits and dashes")
	ErrNoStack      = errors.New("no stack of Grafana Cloud has this name, or the token may not read it")
	ErrUnknownToken = errors.New("this is no token that Grafana Cloud knows")
	ErrStacksRead   = errors.New("the token may not read stacks of Grafana Cloud: it needs the scope stacks:read")
)

// largest is how much of an answer is read: a stack's details are a few
// kilobytes.
const largest = 1 << 20

// stackName is as Grafana Cloud makes it.
var stackName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// stack is what of a stack's details makes a source. The ids are the user
// numbers each part logs in with.
type stack struct {
	PromID    int64  `json:"hmInstancePromId"`
	PromURL   string `json:"hmInstancePromUrl"`
	LogsID    int64  `json:"hlInstanceId"`
	LogsURL   string `json:"hlInstanceUrl"`
	TracesID  int64  `json:"htInstanceId"`
	TracesURL string `json:"htInstanceUrl"`
}

type connections struct {
	OTLP string `json:"otlpHttpUrl"`
}

// Source is the source of a stack, read through client from the API of
// Grafana Cloud at api (https://grafana.com/api), with a token that may read
// stacks (the scope stacks:read). The token that reads the parts is another
// matter: the admin may give the same one, with metrics:read, logs:read and
// traces:read too.
func Source(ctx context.Context, client *http.Client, api, name, token string) (observability.Source, error) {
	if !stackName.MatchString(name) {
		return observability.Source{}, ErrStackName
	}
	if err := observability.CheckToken(token); err != nil {
		return observability.Source{}, err
	}
	var details stack
	if err := read(ctx, client, api+"/instances/"+name, token, &details); err != nil {
		return observability.Source{}, err
	}
	var connected connections
	if err := read(ctx, client, api+"/instances/"+name+"/connections", token, &connected); err != nil {
		return observability.Source{}, err
	}
	if details.PromURL == "" || details.LogsURL == "" || details.TracesURL == "" || connected.OTLP == "" {
		return observability.Source{}, fmt.Errorf("%w (Grafana Cloud told of a stack without the address of a part)", observability.ErrUnreachable)
	}
	if details.PromID <= 0 || details.LogsID <= 0 || details.TracesID <= 0 {
		return observability.Source{}, fmt.Errorf("%w (Grafana Cloud told of a stack without the user number of a part)", observability.ErrUnreachable)
	}
	// Each part is read where Grafana's own data sources read it.
	return observability.Source{
		PushAddress: strings.TrimSuffix(connected.OTLP, "/") + "/otlp",
		Metrics:     observability.Part{Address: strings.TrimSuffix(details.PromURL, "/") + "/api/prom", User: strconv.FormatInt(details.PromID, 10)},
		Logs:        observability.Part{Address: strings.TrimSuffix(details.LogsURL, "/"), User: strconv.FormatInt(details.LogsID, 10)},
		Traces:      observability.Part{Address: strings.TrimSuffix(details.TracesURL, "/") + "/tempo", User: strconv.FormatInt(details.TracesID, 10)},
	}, nil
}

// read asks the API for what is at an address, and reads it into answer.
func read(ctx context.Context, client *http.Client, address, token string, answer any) error {
	// The name passed stackName, so the address parses.
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, address, http.NoBody)
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("%w (%s)", observability.ErrUnreachable, err.Error())
	}
	defer func() { _ = response.Body.Close() }()
	switch {
	case response.StatusCode == http.StatusUnauthorized:
		return ErrUnknownToken
	case response.StatusCode == http.StatusForbidden:
		return ErrStacksRead
	case response.StatusCode == http.StatusNotFound:
		return ErrNoStack
	case response.StatusCode/100 != 2:
		return fmt.Errorf("%w (status %d)", observability.ErrUnreachable, response.StatusCode)
	}
	if err := json.UnmarshalRead(io.LimitReader(response.Body, largest), answer); err != nil {
		return fmt.Errorf("%w (%s)", observability.ErrUnreachable, err.Error())
	}
	return nil
}
