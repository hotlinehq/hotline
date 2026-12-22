package adminapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"uuid"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/operation"
	"hotline-control-plane/internal/proxies"
	"hotline-control-plane/internal/specs"
)

// Handler serves the admin API. What an operation cannot do goes to the
// log, and so does everything that matters for security, with no secret in it.
// ready says why calls cannot be taken now, if they cannot, and opampURL is
// where proxies connect, empty when nobody set it.
func Handler(ready func(context.Context) error, users *accounts.Accounts, fleet *proxies.Proxies, apiSpecs *specs.Specs, opampURL string, logger *slog.Logger) http.Handler {
	operations := operation.Handler(Routes(api{ready, users, fleet, apiSpecs, newFileTurns(), opampURL, logger}), logger)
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
	ready    func(context.Context) error
	users    *accounts.Accounts
	proxies  *proxies.Proxies
	specs    *specs.Specs
	files    *fileTurns
	opampURL string
	logger   *slog.Logger
}

// refused is the reply to what the domain refuses. Any other error stays as
// it is.
func refused(err error) error {
	if invalid, ok := errors.AsType[*specs.InvalidError](err); ok {
		return &operation.ProblemError{
			Status: http.StatusUnprocessableEntity, Detail: "the proxies cannot use this spec",
			Errors: each(invalid.Problems, func(problem string) operation.BrokenRule {
				return operation.BrokenRule{Place: "body.file", Detail: problem}
			}),
		}
	}
	switch {
	case errors.Is(err, accounts.ErrName), errors.Is(err, proxies.ErrName):
		return brokenRule("body.name", err)
	case errors.Is(err, accounts.ErrEmail):
		return brokenRule("body.email", err)
	case errors.Is(err, proxies.ErrTags):
		return brokenRule("body.tags", err)
	case errors.Is(err, accounts.ErrNotFound), errors.Is(err, accounts.ErrLink), errors.Is(err, proxies.ErrNotFound), errors.Is(err, specs.ErrNotFound):
		return &operation.ProblemError{Status: http.StatusNotFound, Detail: err.Error()}
	case errors.Is(err, accounts.ErrNotAdmin):
		return errNotAllowed
	case errors.Is(err, specs.ErrBusy):
		return &operation.ProblemError{Status: http.StatusServiceUnavailable, Detail: err.Error()}
	}
	for _, conflict := range []error{
		accounts.ErrNameTaken, accounts.ErrEmailTaken, accounts.ErrAlreadyMember, accounts.ErrLastAdmin, accounts.ErrHasAdmin, accounts.ErrNotAlone,
		proxies.ErrNameTaken,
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

// logDone logs what a user did, and from where.
func (a api) logDone(ctx context.Context, change string, user uuid.UUID, more ...any) {
	a.logger.InfoContext(ctx, change, append([]any{"user.id", user.String(), "client.address", addressOf(ctx).String()}, more...)...)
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
