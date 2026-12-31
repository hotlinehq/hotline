package adminapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"uuid"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/apikeys"
	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/loginservice"
	"hotline-control-plane/internal/observability"
	"hotline-control-plane/internal/observabilitysource"
	"hotline-control-plane/internal/operation"
	"hotline-control-plane/internal/proxies"
	"hotline-control-plane/internal/proxyconfigs"
	"hotline-control-plane/internal/specs"
)

// Handler serves the admin API. What an operation cannot do goes to the
// log, and so does everything that matters for security, with no secret in it.
// ready says why calls cannot be taken now, if they cannot, and opampURL is
// where proxies connect, empty when nobody set it. google is nil when nobody
// set up the login with it.
func Handler(ready func(context.Context) error, users *accounts.Accounts, google Google, services *loginservice.Services, fleet *proxies.Proxies, apiSpecs *specs.Specs, customers *integrations.Integrations, configs *proxyconfigs.ProxyConfigs, keys *apikeys.Keys, sources *observabilitysource.Sources, opampURL string, logger *slog.Logger) http.Handler {
	operations := operation.Handler(Routes(api{ready, users, google, services, fleet, apiSpecs, customers, configs, keys, sources, newFileTurns(), opampURL, logger}), logger)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// It is no address when the server listens on no network, and then
		// all such callers count as one.
		from, _ := netip.ParseAddrPort(r.RemoteAddr)
		operations.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), addressKey{}, from.Addr().Unmap())))
	})
}

// addressKey is where the context of every call has the caller's address.
type addressKey struct{}

func addressOf(ctx context.Context) netip.Addr {
	address, _ := ctx.Value(addressKey{}).(netip.Addr)
	return address
}

// api does the operations of the admin API. It turns what a request holds
// into our own domain's types and back: no generated type leaves this
// package (Peter, 2026-12-21).
type api struct {
	ready  func(context.Context) error
	users  *accounts.Accounts
	google Google
	// services are the organizations' own login services.
	services *loginservice.Services
	proxies  *proxies.Proxies
	specs    *specs.Specs
	// customers has the apis of vendors too.
	customers *integrations.Integrations
	configs   *proxyconfigs.ProxyConfigs
	keys      *apikeys.Keys
	// sources are the organizations' observability sources.
	sources  *observabilitysource.Sources
	files    *fileTurns
	opampURL string
	logger   *slog.Logger
}

// refused is the reply to what the domain refuses. Any other error stays as
// it is.
func refused(err error) error {
	if taken, is := errors.AsType[*integrations.NameTakenError](err); is {
		return &operation.ProblemError{Status: http.StatusConflict, Detail: err.Error(), Existing: taken.ID}
	}
	if settings, is := errors.AsType[*proxyconfigs.SettingsError](err); is {
		return &operation.ProblemError{
			Status: http.StatusUnprocessableEntity, Detail: "a proxy could not use these settings",
			Errors: each(settings.Problems, func(problem string) operation.BrokenRule { return operation.BrokenRule{Place: "body", Detail: problem} }),
		}
	}
	if _, is := errors.AsType[*proxyconfigs.TieError](err); is {
		return &operation.ProblemError{Status: http.StatusConflict, Detail: err.Error()}
	}
	switch {
	case errors.Is(err, accounts.ErrName), errors.Is(err, proxies.ErrName), errors.Is(err, integrations.ErrName), errors.Is(err, apikeys.ErrName), errors.Is(err, proxyconfigs.ErrName), errors.Is(err, proxyconfigs.ErrPartName):
		return brokenRule("body.name", err)
	case errors.Is(err, proxyconfigs.ErrCollector), errors.Is(err, proxyconfigs.ErrCertificate):
		return brokenRule("body.settings", err)
	case errors.Is(err, specs.ErrAddress):
		return brokenRule("body.from.url", err)
	case errors.Is(err, accounts.ErrLoginName):
		return brokenRule("body.name", err)
	case errors.Is(err, accounts.ErrReturnAddress):
		return brokenRule("body.returnAddress", err)
	case errors.Is(err, accounts.ErrProvider), errors.Is(err, loginservice.ErrUnreachable):
		return brokenRule("body.provider", err)
	case errors.Is(err, accounts.ErrClient):
		return brokenRule("body.clientId", err)
	case errors.Is(err, loginservice.ErrSecret):
		return brokenRule("body.clientSecret", err)
	case errors.Is(err, accounts.ErrEmail):
		return brokenRule("body.email", err)
	case errors.Is(err, proxies.ErrTags), errors.Is(err, integrations.ErrTags), errors.Is(err, proxyconfigs.ErrTags):
		return brokenRule("body.tags", err)
	case errors.Is(err, apikeys.ErrEnd):
		return brokenRule("body.endsAt", err)
	// The schema of a query already refuses any other measure.
	case errors.Is(err, observability.ErrStep):
		return brokenRule("body.stepSeconds", err)
	case errors.Is(err, observability.ErrProxies):
		return brokenRule("body.serviceInstanceIds", err)
	case errors.Is(err, observability.ErrFrom):
		return brokenRule("body.from", err)
	case errors.Is(err, observability.ErrUntil):
		return brokenRule("body.until", err)
	case errors.Is(err, observability.ErrPoints):
		return brokenRule("body", err)
	case errors.Is(err, observability.ErrPushAddress):
		return brokenRule("body.pushAddress", err)
	case errors.Is(err, observability.ErrToken):
		return brokenRule("body.token", err)
	case errors.Is(err, integrations.ErrHosts):
		return brokenRule("body.hosts", err)
	case errors.Is(err, integrations.ErrNoSpec):
		return brokenRule("body.specVersionId", err)
	case errors.Is(err, integrations.ErrNoAPI), errors.Is(err, integrations.ErrSharedHost):
		return brokenRule("body.apiIds", err)
	case errors.Is(err, apikeys.ErrNotFound), errors.Is(err, integrations.ErrNotFound), errors.Is(err, integrations.ErrAPINotFound), errors.Is(err, accounts.ErrNotFound), errors.Is(err, accounts.ErrLink), errors.Is(err, proxies.ErrNotFound), errors.Is(err, specs.ErrNotFound), errors.Is(err, specs.ErrNoUpload), errors.Is(err, proxyconfigs.ErrNotFound), errors.Is(err, proxyconfigs.ErrPartNotFound), errors.Is(err, proxyconfigs.ErrNoPart):
		return &operation.ProblemError{Status: http.StatusNotFound, Detail: err.Error()}
	case errors.Is(err, accounts.ErrNoLoginService), errors.Is(err, loginservice.ErrNothingToTest):
		return &operation.ProblemError{Status: http.StatusNotFound, Detail: err.Error()}
	case errors.Is(err, observabilitysource.ErrNoSource):
		return &operation.ProblemError{Status: http.StatusNotFound, Detail: err.Error()}
	case errors.Is(err, loginservice.ErrNoKey), errors.Is(err, observabilitysource.ErrNoKey):
		return &operation.ProblemError{Status: http.StatusServiceUnavailable, Detail: err.Error()}
	case errors.Is(err, accounts.ErrOwnLogin):
		return &operation.ProblemError{Status: http.StatusForbidden, Detail: err.Error()}
	case errors.Is(err, accounts.ErrNotAdmin):
		return errNotAllowed
	}
	for _, conflict := range []error{
		accounts.ErrNameTaken, accounts.ErrEmailTaken, accounts.ErrAlreadyMember, accounts.ErrLastAdmin, accounts.ErrHasAdmin, accounts.ErrNotAlone, accounts.ErrLoginNameTaken, accounts.ErrLoginNameUsed,
		proxies.ErrNameTaken, apikeys.ErrNameTaken, specs.ErrNameTaken, specs.ErrNoFile, specs.ErrNotConverted, specs.ErrNotJoined, specs.ErrNotCompared, specs.ErrOtherSpec, specs.ErrNotReady, specs.ErrChecking, specs.ErrReady,
		integrations.ErrAPINameTaken, integrations.ErrAPIUsed, integrations.ErrHostUsed,
		proxyconfigs.ErrNameTaken, proxyconfigs.ErrOldVersion, proxyconfigs.ErrTooMany, proxyconfigs.ErrNoSource,
		proxyconfigs.ErrPartNameTaken, proxyconfigs.ErrPartInUse, proxyconfigs.ErrPartOldVersion, proxyconfigs.ErrPartChanged, proxyconfigs.ErrTooManyParts,
	} {
		if errors.Is(err, conflict) {
			return &operation.ProblemError{Status: http.StatusConflict, Detail: err.Error()}
		}
	}
	return err
}

func brokenRule(place string, err error) error {
	return &operation.ProblemError{
		Status: http.StatusUnprocessableEntity, Detail: "the request breaks a rule of the API",
		Errors: []operation.BrokenRule{{Place: place, Detail: err.Error()}},
	}
}

// logDone logs what a user did, or a program with an API key, from where and, for a
// call inside an organization, in which.
func (a api) logDone(ctx context.Context, change string, by uuid.UUID, more ...any) {
	who := "user.id"
	if ctx.Value(keyKey{}) != nil {
		who = "caller.api_key.id"
	}
	attributes := []any{who, by.String(), "client.address", addressOf(ctx).String()}
	if organization := organizationIn(ctx); organization != uuid.Nil() {
		attributes = append(attributes, "organization.id", organization.String())
	}
	a.logger.InfoContext(ctx, change, append(attributes, more...)...)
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
