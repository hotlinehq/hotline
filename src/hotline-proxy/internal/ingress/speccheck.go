package ingress

import (
	"net/http"
	"time"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/spec"
)

// checkRequest starts the check of the request.
func (c *call) checkRequest(start time.Time) {
	if !c.plan.request {
		return
	}
	c.reqCheck.Begin(c.logContext(), start, c.reqBody, nil, func() (spec.Checked, spec.Route) {
		// A body the proxy never read whole from the app never went whole
		// to the vendor: the vendor answered first, or the call broke off.
		// Asked before the copy is taken, so a whole body has a whole copy.
		unsent := !c.reqBody.Whole(c.in.ContentLength)
		body := c.reqBody.Copied()
		body.Unsent = unsent
		route := c.route
		if c.plan.routeInBody {
			// The route is in the body, so this check finds it, and hands
			// it back with what it found.
			route = c.api.Spec.Find(spec.Exchange{
				Method:      c.in.Method,
				EscapedPath: c.target.EscapedPath(),
				RawQuery:    c.target.RawQuery,
				Header:      c.in.Header,
				Action:      c.api.Spec.BodyAction(c.in.Header.Get("Content-Type"), body),
			})
		}
		found := c.api.Spec.CheckRequest(route, spec.Exchange{
			Method:      c.in.Method,
			EscapedPath: c.target.EscapedPath(),
			RawQuery:    c.target.RawQuery,
			Header:      c.in.Header,
			Body:        body,
		})
		return picked(c.api.Checks, found, true), route
	})
}

// checkResponse starts the check of the response.
func (c *call) checkResponse(start time.Time, resp *http.Response) {
	if resp == nil || !c.plan.response {
		return
	}
	// The status and headers are read now, in the goroutine that has the
	// response: once it has passed on, such as for a WebSocket's 101, the
	// forwarder may change the response while the check runs on its own.
	status, header := resp.StatusCode, resp.Header
	var after <-chan struct{}
	if c.plan.routeInBody {
		// The route is known only once the request's check has read the
		// body, so the response's check joins the line after it, and never
		// holds a worker while it waits. finish starts the request check
		// for every call.
		after = c.reqCheck.Done()
	}
	c.responseCheck.Begin(c.logContext(), start, c.respBody, after, func() (spec.Checked, spec.Route) {
		// For a spec that names its action in the body, the request's
		// check has ended and found the route; when it gave way in a full
		// line, there is no route.
		route := c.specRoute()
		found := c.api.Spec.CheckResponse(route, spec.Exchange{
			Status:         status,
			ResponseHeader: header,
			ResponseBody:   c.respBody.Copied(),
		})
		return picked(c.api.Checks, found, false), route
	})
}

// specRoute is the call's route in the spec: the one found as the call
// started, or, for a spec that names its action in the body, the one the
// request's check found. Only the response's check and the record call it,
// once the request's check has ended; a check that gave way in a full
// line found no route.
func (c *call) specRoute() spec.Route {
	if c.plan.routeInBody {
		return c.reqCheck.Route()
	}
	return c.route
}

// picked keeps what the check found in the parts the api checks. A part
// left out leaves no finding, and no skipped reason when it was the body
// that would have been skipped.
func picked(parts config.Parts, found spec.Checked, request bool) spec.Checked {
	if parts == config.AllParts {
		return found
	}
	findings, body := &found.Response, config.PartResponseBody
	if request {
		findings, body = &found.Request, config.PartBody
	}
	kept := (*findings)[:0]
	for _, r := range *findings {
		if parts.Has(partOf(r.Part, request)) {
			kept = append(kept, r)
		}
	}
	*findings = kept
	if !parts.Has(body) && found.Skipped != "no_spec_route" {
		found.Skipped = ""
	}
	return found
}

// partOf is the checks entry that a finding's part belongs to.
func partOf(part string, request bool) config.Parts {
	switch part {
	case "query":
		return config.PartQuery
	case "cookie":
		return config.PartCookies
	case "header":
		if request {
			return config.PartHeaders
		}
		return config.PartResponseHeaders
	case "body":
		if request {
			return config.PartBody
		}
		return config.PartResponseBody
	case "status":
		return config.PartStatus
	}
	return config.PartPath
}
