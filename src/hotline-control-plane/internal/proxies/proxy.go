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
// no calls, so its health checks say alive and not ready.
const IdleConfig = `# From Hotline's control plane: no config matches this proxy's tags yet.
listeners: {}
`

// Config is the config of all proxies with some tags.
type Config struct {
	// Text is the config file. Hash is another one for each text and each version
	// of a proxy config, also when both say the same: a proxy that could not use
	// one tries the next. The files of the specs in the text never change, so the
	// hash stands for them too.
	Text []byte
	Hash Hash
	// SpecVersions are the versions of specs that it names.
	SpecVersions []uuid.UUID
	// ProxyConfig is the ID of the proxy config it is made of, and Version which
	// version of that. IdleConfig is made of none.
	ProxyConfig uuid.UUID
	Version     int
	// Problem says why no proxy can be sent it, empty when one can.
	Problem string
}

// Configs finds the config for a proxy, and the integrations it knows.
type Configs interface {
	// ConfigFor gives the config for the proxies of an organization that have
	// these tags, nil when none is for them.
	ConfigFor(ctx context.Context, organization uuid.UUID, tags map[string]string) (*Config, error)
	// SpecFiles gives the files of the specs that a config names, by their names
	// in it.
	SpecFiles(ctx context.Context, organization uuid.UUID, config *Config) (map[string][]byte, error)
	// KnownIntegrations gives those of the IDs whose integrations a proxy with
	// these tags knows, each with the names its config has for the apis.
	KnownIntegrations(ctx context.Context, organization uuid.UUID, tags map[string]string, ids []uuid.UUID) (map[uuid.UUID][]string, error)
	// ChangedIntegrations tells which integrations were changed or deleted after a
	// revision of the organization, and which revision it has now. With all, any
	// of them may have changed. A change is remembered for an hour at least.
	ChangedIntegrations(ctx context.Context, organization uuid.UUID, after int64) (changed []uuid.UUID, all bool, now int64, err error)
}

func idleConfig() *Config {
	return &Config{Text: []byte(IdleConfig), Hash: sha256.Sum256([]byte(IdleConfig))}
}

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
	// Applied is a proxy that runs the config that is for it.
	Applied State = "applied"
	// Idle is a proxy that runs IdleConfig.
	Idle State = "idle"
	// Orphaned is a proxy that keeps the last config it took, as none is for it
	// any more.
	Orphaned State = "orphaned"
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
	// Runtime is the Go it was built with, such as go1.27.4, empty when it
	// said none.
	Runtime string
	// ServiceInstanceID is the service.instance.id its records, traces and
	// metrics carry, which a query of its telemetry finds it by.
	ServiceInstanceID string
	// Connection is the ID of its connection, uuid.Nil() when it has none.
	Connection uuid.UUID
	LastSeenAt time.Time
	State      State
	// Problem says why the proxy is in state Failed or Refused.
	Problem string
	// Config is the config that State is about, the zero hash for none.
	Config Hash
	// Took is the last config it took, which it runs, the zero hash for none.
	Took Hash
	// ProxyConfig is the ID of the proxy config that Config is made of, and
	// ProxyConfigVersion which version of that. They are zero for none.
	ProxyConfig        uuid.UUID
	ProxyConfigVersion int
}

// Report is what a proxy says. It may leave out what it said before.
type Report struct {
	Proxy, Connection uuid.UUID
	// Tags, Version, Runtime and ServiceInstanceID belong together. Tags is
	// nil when all are left out.
	Tags              map[string]string
	Version           string
	Runtime           string
	ServiceInstanceID string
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

// View is a part of the list of proxies.
type View string

// The views of the list of proxies.
const (
	// All are all of them.
	All View = ""
	// Attention are those connected in a state that somebody has to look at,
	// one of AttentionStates.
	Attention View = "attention"
	// Connected are those with a connection that were heard of lately.
	Connected View = "connected"
	// NotConnected are the others.
	NotConnected View = "notConnected"
)

// AttentionStates are the states of the proxies in Attention.
func AttentionStates() []State { return []State{Failed, Refused, Orphaned} }

// Query picks a page of the proxies.
type Query struct {
	View View
	// Search is words that each are in the ID, the service instance ID or a
	// tag written name=value, in any case of letters. An empty one finds all.
	Search string
	// After is the ID that the ones before end with, uuid.Nil() for the first
	// ones.
	After uuid.UUID
	// Limit is how many to give at most.
	Limit int
}

// Filter is what a store picks the proxies of an organization by.
type Filter struct {
	// SeenAfter leaves out those not seen since. A proxy is connected when it
	// has a Connection and was seen after HeardAfter.
	SeenAfter, HeardAfter time.Time
	// Connected, when it is not nil, keeps those that are or are not, and
	// States, when it is not nil, those connected in one of these states.
	Connected *bool
	States    []State
	// Words are each in the proxy's SearchText.
	Words []string
	// After is the ID the ones before end with, and Most how many to give at
	// most.
	After uuid.UUID
	Most  int
}

// SearchText is what a search looks in: the ID, the service instance ID and
// each tag written name=value, in small letters. It is made here and not by a store, as which
// small letters a database knows depends on how it was set up.
func (p Proxy) SearchText() string {
	said := []string{p.ID.String(), p.ServiceInstanceID}
	for _, name := range slices.Sorted(maps.Keys(p.Tags)) {
		said = append(said, name+"="+p.Tags[name])
	}
	return strings.ToLower(strings.Join(said, " "))
}

// Counts are how many proxies each view has.
type Counts struct {
	All, Attention, Connected, NotConnected int
}

// List gives a page of the proxies of an organization that were seen in the
// last 7 days, in the order of their IDs, and whether more come after it.
// Those that are not connected have no Connection.
func (p *Proxies) List(ctx context.Context, organization uuid.UUID, query Query) (page []Proxy, more bool, err error) {
	words := strings.Fields(strings.ToLower(query.Search))
	// No tag has such letters, and a store may not know them.
	if !naming.OneLine(strings.Join(words, " ")) {
		return []Proxy{}, false, nil
	}
	now := p.now()
	filter := Filter{
		SeenAfter: now.Add(-forgottenAfter), HeardAfter: now.Add(-silentAfter), Words: words,
		// One more than asked tells whether there are more, without counting them.
		After: query.After, Most: query.Limit + 1,
	}
	yes, no := true, false
	switch query.View {
	case Attention:
		filter.Connected, filter.States = &yes, AttentionStates()
	case Connected:
		filter.Connected = &yes
	case NotConnected:
		filter.Connected = &no
	}
	page, err = p.store.Proxies(ctx, organization, filter)
	for i := range page {
		if now.Sub(page[i].LastSeenAt) >= silentAfter {
			page[i].Connection = uuid.Nil()
		}
	}
	if len(page) > query.Limit {
		return page[:query.Limit], true, err
	}
	return page, false, err
}

// CountViews counts the proxies of an organization in each view of List.
func (p *Proxies) CountViews(ctx context.Context, organization uuid.UUID) (Counts, error) {
	now := p.now()
	connected, notConnected, err := p.store.CountOrganizationProxies(ctx, organization, now.Add(-forgottenAfter), now.Add(-silentAfter))
	counts := Counts{NotConnected: notConnected}
	for state, count := range connected {
		counts.Connected += count
		if slices.Contains(AttentionStates(), state) {
			counts.Attention += count
		}
	}
	counts.All = counts.Connected + counts.NotConnected
	return counts, err
}

// Count gives how many connected proxies each organization has in each state,
// also in those where it has none. One without connected proxies is left out.
func (p *Proxies) Count(ctx context.Context) (map[uuid.UUID]map[State]int64, error) {
	counts, err := p.store.CountProxies(ctx, p.now().Add(-silentAfter))
	for _, ofState := range counts {
		for _, state := range []State{Sent, Applied, Idle, Orphaned, Failed, Refused} {
			ofState[state] += 0
		}
	}
	return counts, err
}

// Closed says that a connection of a proxy was closed. The proxy may have
// another one already, which stays.
func (p *Proxies) Closed(ctx context.Context, organization, proxy, connection uuid.UUID) error {
	return p.store.CloseProxyConnection(ctx, organization, proxy, connection)
}

// Report takes what a proxy says that connected with a token. It gives the
// proxy as it is now, which has to be sent its config while its state is Sent,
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
		after.Tags, after.Version, after.Runtime = report.Tags, cut(report.Version, 100), cut(report.Runtime, 100)
		after.ServiceInstanceID = cut(report.ServiceInstanceID, 100)
	}
	unfit := unfitTags(after.Tags)
	if unfit != "" {
		after.Tags = map[string]string{}
	}
	want, err := p.configs.ConfigFor(ctx, after.Organization, after.Tags)
	if err != nil {
		return Proxy{}, "", err
	}
	if problem := cmp.Or(unfit, wrongTags(after.Tags, token.Tags)); problem != "" {
		after.State, after.Problem = Refused, problem
		after.Config, after.ProxyConfig, after.ProxyConfigVersion = Hash{}, uuid.Nil(), 0
	} else {
		after.takeConfig(report, want)
	}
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

// Follow finds out whether another config is for a proxy than when it said
// something last, which gave it as it is here. If so, it gives the proxy as it
// is now, which has to be sent its config when its state is Sent. A proxy that
// said nothing yet, the zero Proxy, has no config to follow, and one with a
// newer connection is followed there.
func (p *Proxies) Follow(ctx context.Context, proxy Proxy) (Proxy, bool, error) {
	if proxy.ID == uuid.Nil() || proxy.State == Refused {
		return Proxy{}, false, nil
	}
	want, err := p.configs.ConfigFor(ctx, proxy.Organization, proxy.Tags)
	if err != nil {
		return Proxy{}, false, err
	}
	now := proxy
	now.follow(want)
	if reflect.DeepEqual(now, proxy) {
		return Proxy{}, false, nil
	}
	stored, err := p.store.Proxy(ctx, proxy.Organization, proxy.ID)
	if err == nil && stored.Connection == proxy.Connection {
		return now, true, p.store.PutProxy(ctx, now)
	}
	if errors.Is(err, ErrNoProxy) {
		err = nil
	}
	return Proxy{}, false, err
}

// Files gives the config that a proxy in state Sent has to be sent, and the
// files of the specs that it names, by their names in it. It gives none when
// another config is for the proxy by now: Follow or its next Report tells.
func (p *Proxies) Files(ctx context.Context, proxy Proxy) (*Config, map[string][]byte, error) {
	if idle := idleConfig(); proxy.Config == idle.Hash {
		return idle, nil, nil
	}
	config, err := p.configs.ConfigFor(ctx, proxy.Organization, proxy.Tags)
	if err != nil || config == nil || config.Hash != proxy.Config {
		return nil, nil, err
	}
	specs, err := p.configs.SpecFiles(ctx, proxy.Organization, config)
	return config, specs, err
}

// KnownIntegrations gives those of the IDs whose integrations the proxy knows,
// each with the names its config has for the apis.
func (p *Proxies) KnownIntegrations(ctx context.Context, proxy Proxy, ids []uuid.UUID) (map[uuid.UUID][]string, error) {
	return p.configs.KnownIntegrations(ctx, proxy.Organization, proxy.Tags, ids)
}

// ChangedIntegrations tells which integrations of the proxy's organization were
// changed or deleted after a revision of it, as Configs says.
func (p *Proxies) ChangedIntegrations(ctx context.Context, proxy Proxy, after int64) (changed []uuid.UUID, all bool, now int64, err error) {
	return p.configs.ChangedIntegrations(ctx, proxy.Organization, after)
}

// takeConfig finds the state of the proxy after a report, where want is the
// config for it.
func (p *Proxy) takeConfig(report Report, want *Config) {
	switch {
	case report.Config == Hash{}:
	case report.Problem == "":
		p.Took = report.Config
	default:
		p.State, p.Problem, p.Config = Failed, cut(report.Problem, 2000), report.Config
		if p.Took == report.Config {
			p.Took = Hash{}
		}
	}
	p.follow(want)
}

// follow finds the state of the proxy when want is the config for it.
func (p *Proxy) follow(want *Config) {
	idle := idleConfig()
	if want == nil {
		if p.Took != (Hash{}) && p.Took != idle.Hash {
			if p.Config != p.Took {
				// It did not take the last one it was sent, and it is not kept
				// which version the one before was.
				p.ProxyConfig, p.ProxyConfigVersion = uuid.Nil(), 0
			}
			p.State, p.Problem, p.Config = Orphaned, "", p.Took
			return
		}
		want = idle
	}
	// It failed if it said so of this very config, and not of one before.
	hasFailed := p.State == Failed && p.Config == want.Hash
	p.Config, p.ProxyConfig, p.ProxyConfigVersion = want.Hash, want.ProxyConfig, want.Version
	switch {
	case want.Problem != "":
		p.State, p.Problem = Failed, want.Problem
	case p.Took == idle.Hash && want.Hash == idle.Hash:
		p.State, p.Problem = Idle, ""
	case p.Took == want.Hash:
		p.State, p.Problem = Applied, ""
	case !hasFailed:
		p.State, p.Problem = Sent, ""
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
