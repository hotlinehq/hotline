package proxies

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
	"uuid"

	"hotline-control-plane/internal/naming"
)

var (
	// ErrNoProxy is what a Store answers for a proxy it does not have.
	ErrNoProxy = errors.New("no such proxy")
	// ErrNotDescribed asks a proxy to say everything of itself again.
	ErrNotDescribed = errors.New("the proxy has not said who it is")
	// ErrSecret and ErrTooManyTries refuse who connects.
	ErrSecret       = errors.New("no proxy token has this secret")
	ErrTooManyTries = errors.New("too many tries with a wrong proxy token: try again in 10 minutes")
)

// IdleConfig is the config of a proxy that no other config is for: it takes
// no calls and answers health checks, as alive and not ready.
const IdleConfig = `# From Hotline's control plane: no config matches this proxy's tags yet.
admin:
  address: tcp://:8081
listeners: {}
`

func idleHash() Hash { return sha256.Sum256([]byte(IdleConfig)) }

const (
	// forgottenAfter is how long a proxy that is gone stays in the list.
	forgottenAfter = 7 * 24 * time.Hour
	// silentAfter is when a proxy counts as not connected though nobody saw
	// its connection close, such as when the control plane was killed. A
	// connected one says something every 30 seconds.
	silentAfter = 90 * time.Second
	// keptEvery is how often a proxy with nothing new to say is stored.
	keptEvery = 20 * time.Second

	// mostKept is how many proxies of one organization are kept, connected or
	// not, so that nobody with a token fills the store.
	mostKept = 10_000

	mostTries = 100
	// mostNetworks is how many networks are counted apart. Those above it are
	// counted together, so that nobody without a token fills the memory.
	mostNetworks = 100_000
	triesWindow  = 10 * time.Minute
)

// State is what became of the config a proxy was sent.
type State string

// The states of a proxy.
const (
	// Sent is a proxy that has not said yet what it did with its config.
	Sent State = "sent"
	// Idle is a proxy that runs IdleConfig.
	Idle State = "idle"
	// Failed is a proxy that did not take its config.
	Failed State = "failed"
	// Refused is a proxy without the tags its token asks for. It gets no
	// config.
	Refused State = "refused"
)

// Proxy is one run of a Hotline proxy: when it starts again it is another.
type Proxy struct {
	// ID is what the proxy chose at its start. It is its own only within the
	// organization.
	ID           uuid.UUID
	Organization uuid.UUID
	// Token is the ID of the token it connected with, which may be deleted.
	Token   uuid.UUID
	Tags    map[string]string
	Version string
	// Connection is the ID of its connection, uuid.Nil() when it has none.
	Connection uuid.UUID
	LastSeenAt time.Time
	State      State
	// Problem says why the proxy is in state Failed or Refused.
	Problem string
	// Config is the config that State is about, the zero hash for none.
	Config Hash
}

// Report is what a proxy says. It may leave out what it said before.
type Report struct {
	Proxy, Connection uuid.UUID
	// Tags and Version belong together. Tags is nil when both are left out.
	Tags    map[string]string
	Version string
	// Config is the config the proxy took, or did not for the Problem. It is
	// the zero hash when left out.
	Config  Hash
	Problem string
}

// TokenOf gives the token with the secret, for who connects from an address.
// A right secret works however many wrong ones came from the address, as many
// proxies may share one. Each control plane counts for itself.
func (p *Proxies) TokenOf(ctx context.Context, secret string, from netip.Addr) (Token, error) {
	token, err := p.store.ProxyTokenBySecret(ctx, sha256.Sum256([]byte(secret)))
	if !errors.Is(err, ErrNotFound) {
		return token, err
	}
	if p.countTry(from) > mostTries {
		return Token{}, ErrTooManyTries
	}
	return Token{}, ErrSecret
}

// countTry counts a try with a wrong secret. All addresses start again at the
// same moment, so none is kept for longer.
func (p *Proxies) countTry(from netip.Addr) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if now := p.now(); now.Sub(p.triesSince) >= triesWindow {
		p.tries, p.triesSince = map[netip.Prefix]int{}, now
	}
	// One computer picks the last 64 bits of an IPv6 address as it likes. The
	// error is that of no address, and all without one count together.
	from = from.Unmap()
	bits := 32
	if from.Is6() {
		bits = 64
	}
	network, _ := from.Prefix(bits)
	if _, counted := p.tries[network]; !counted && len(p.tries) >= mostNetworks {
		network = netip.Prefix{}
	}
	p.tries[network]++
	return p.tries[network]
}

// DeletedTokens gives those of the tokens that were deleted.
func (p *Proxies) DeletedTokens(ctx context.Context, ids []uuid.UUID) ([]uuid.UUID, error) {
	kept, err := p.store.ExistingProxyTokens(ctx, ids)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(ids), func(id uuid.UUID) bool { return slices.Contains(kept, id) }), nil
}

// List gives the proxies of an organization that were seen in the last 7 days,
// in the order of their IDs. Those that are not connected have no Connection.
func (p *Proxies) List(ctx context.Context, organization uuid.UUID) ([]Proxy, error) {
	now := p.now()
	list, err := p.store.Proxies(ctx, organization, now.Add(-forgottenAfter))
	for i := range list {
		if now.Sub(list[i].LastSeenAt) >= silentAfter {
			list[i].Connection = uuid.Nil()
		}
	}
	return list, err
}

// Closed says that a connection of a proxy was closed. The proxy may have
// another one already, which stays.
func (p *Proxies) Closed(ctx context.Context, organization, proxy, connection uuid.UUID) error {
	return p.store.CloseProxyConnection(ctx, organization, proxy, connection)
}

// Report takes what a proxy says that connected with a token. It gives the
// proxy as it is now, which has to be sent IdleConfig while its state is Sent,
// and the state it was in before, empty when it was not known. ErrNotDescribed
// means the proxy has to say everything of itself first.
func (p *Proxies) Report(ctx context.Context, token Token, report Report) (Proxy, State, error) {
	before, err := p.store.Proxy(ctx, token.Organization, report.Proxy)
	known := !errors.Is(err, ErrNoProxy)
	if known && err != nil {
		return Proxy{}, "", err
	}
	// The tags of one that was refused may be unfit to be stored.
	if report.Tags == nil && (!known || before.State == Refused) {
		return Proxy{}, "", ErrNotDescribed
	}
	after := before
	after.ID, after.Organization, after.Token, after.Connection = report.Proxy, token.Organization, token.ID, report.Connection
	if report.Tags != nil {
		after.Tags, after.Version = report.Tags, cut(report.Version, 100)
	}
	after.takeConfig(token, report)
	// No finer than a store keeps it.
	now := p.now().UTC().Truncate(time.Microsecond)
	if known && now.Sub(before.LastSeenAt) < keptEvery && reflect.DeepEqual(after, before) {
		return before, before.State, nil
	}
	after.LastSeenAt = now
	return after, before.State, p.store.PutProxy(ctx, after)
}

// Forget deletes the proxies that were not seen for 7 days, and those of an
// organization seen longest ago when it has more than 10,000. Call it for each
// new proxy, so that they do not pile up. A connected one that it deletes
// comes back with its next message.
func (p *Proxies) Forget(ctx context.Context, organization uuid.UUID) error {
	if err := p.store.DeleteProxies(ctx, p.now().Add(-forgottenAfter)); err != nil {
		return err
	}
	return p.store.KeepLatestProxies(ctx, organization, mostKept)
}

// takeConfig finds the state of the proxy after a report.
func (p *Proxy) takeConfig(token Token, report Report) {
	unfit := unfitTags(p.Tags)
	if unfit != "" {
		p.Tags = map[string]string{}
	}
	if problem := cmp.Or(unfit, wrongTags(p.Tags, token.Tags)); problem != "" {
		p.State, p.Problem, p.Config = Refused, problem, Hash{}
		return
	}
	if report.Config != (Hash{}) {
		p.State, p.Problem, p.Config = Idle, cut(report.Problem, 2000), report.Config
		if p.Problem != "" {
			p.State = Failed
		}
	}
	if idle := idleHash(); p.Config != idle {
		p.State, p.Problem, p.Config = Sent, "", idle
	}
}

// unfitTags says why tags cannot be a proxy's, empty when they can.
func unfitTags(tags map[string]string) string {
	if len(tags) > naming.MostTags {
		return "the proxy has more than 20 tags"
	}
	for _, name := range slices.Sorted(maps.Keys(tags)) {
		if name == "" || !naming.Fits(name, 100) || !naming.Fits(tags[name], 200) {
			return fmt.Sprintf("the proxy's tag %q is not a name of 1 to 100 characters with a value of at most 200, on one line", cut(name, 100))
		}
	}
	return ""
}

// wrongTags says which of the tags a token asks for a proxy does not have,
// empty when it has them all.
func wrongTags(tags, wanted map[string]string) string {
	for _, name := range slices.Sorted(maps.Keys(wanted)) {
		value, has := tags[name]
		if !has {
			return fmt.Sprintf("the proxy token asks for the tag %s=%s, and the proxy has no tag %s", name, wanted[name], name)
		}
		if value != wanted[name] {
			return fmt.Sprintf("the proxy token asks for the tag %s=%s, and the proxy has %s=%s", name, wanted[name], name, value)
		}
	}
	return ""
}

// cut makes a text a proxy sent fit to be stored and shown: at most so many
// characters, and none that nobody can see, but for new lines.
func cut(text string, most int) string {
	visible := []rune(strings.Map(func(r rune) rune {
		if r == '\n' || unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, text))
	return string(visible[:min(len(visible), most)])
}
