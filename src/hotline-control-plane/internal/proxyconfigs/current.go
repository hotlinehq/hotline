package proxyconfigs

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"sync"
	"time"
	"uuid"

	"hotline-control-plane/internal/proxies"
)

const (
	// freshFor is how long what proxies get is taken for the newest, without
	// asking the store. Each proxy asks every few seconds.
	freshFor = 2 * time.Second
	// filesKeptFor is how long a spec file stays in memory after a proxy was sent
	// it, usually up to twice as long, as a change goes to many proxies at once.
	filesKeptFor = time.Minute
	// mostTagSets is how many sets of tags are kept with their config, so that
	// proxies with ever new tags do not fill the memory.
	mostTagSets = 10_000
	// mostSent is how large a config is with its specs. A proxy reads no message
	// above 32 MiB.
	mostSent = 31 << 20
)

// current is what the proxies of one organization get now.
type current struct {
	// reads has room for one, who reads the store. The others need not wait for
	// it, as that takes a while with many integrations.
	reads chan struct{}

	// mu guards what follows, and is never held while the store is read.
	mu sync.Mutex
	// checkedAt is when revision was the newest. It is zero before the first
	// time.
	checkedAt time.Time
	revision  int64
	configs   []ProxyConfig
	apis      []UsedAPI
	// byTags has the config of each set of tags that proxies have, and byHash
	// the same configs, so that proxies with other tags share one.
	byTags map[string]*proxies.Config
	byHash map[proxies.Hash]*proxies.Config

	// filesMu guards the spec files that proxies were sent, by version. It is
	// held while one is read, so that all who need it get the same one.
	filesMu sync.Mutex
	files   map[uuid.UUID][]byte
	// filesUsed is when a proxy was last sent each of them.
	filesUsed map[uuid.UUID]time.Time
}

// ConfigFor gives the config for the proxies of an organization that have these
// tags: the proxy config with the most of them, and the apis of the
// integrations that such proxies know. It is nil when there is none. A change is
// in it 2 seconds later at most, and the time it takes to read it.
func (p *ProxyConfigs) ConfigFor(ctx context.Context, organization uuid.UUID, tags map[string]string) (*proxies.Config, error) {
	p.forgetFiles()
	c := p.currentOf(organization)
	if err := c.refresh(ctx, p.store, organization, p.now); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := string(text(tags))
	config, known := c.byTags[key]
	if !known {
		if len(c.byTags) >= mostTagSets {
			clear(c.byTags)
			clear(c.byHash)
		}
		config = c.make(tags)
		c.byTags[key] = config
	}
	return config, nil
}

func (p *ProxyConfigs) currentOf(organization uuid.UUID) *current {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.current[organization] == nil {
		p.current[organization] = &current{reads: make(chan struct{}, 1), files: map[uuid.UUID][]byte{}, filesUsed: map[uuid.UUID]time.Time{}}
	}
	return p.current[organization]
}

// refresh reads the proxy configs and apis again when they may have changed.
// While somebody else does, it is content with what was read before.
func (c *current) refresh(ctx context.Context, store Store, organization uuid.UUID, now func() time.Time) error {
	_, checkedAt := c.read()
	if now().Sub(checkedAt) < freshFor {
		return nil
	}
	select {
	case c.reads <- struct{}{}:
	default:
		if !checkedAt.IsZero() {
			return nil
		}
		select {
		case c.reads <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	defer func() { <-c.reads }()
	// Somebody else may have read it in the meantime.
	startedAt := now()
	before, checkedAt := c.read()
	if startedAt.Sub(checkedAt) < freshFor {
		return nil
	}
	// It is asked first: what changes from here on has another one.
	revision, err := store.Revision(ctx, organization)
	if err != nil {
		return err
	}
	if !checkedAt.IsZero() && revision == before {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.checkedAt = startedAt
		return nil
	}
	configs, err := store.ProxyConfigs(ctx, organization)
	if err != nil {
		return err
	}
	apis, err := store.UsedAPIs(ctx, organization)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.checkedAt, c.revision, c.configs, c.apis = startedAt, revision, configs, apis
	c.byTags, c.byHash = map[string]*proxies.Config{}, map[proxies.Hash]*proxies.Config{}
	return nil
}

// read says which revision was read last, and when that was the newest.
func (c *current) read() (int64, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.revision, c.checkedAt
}

// forgetFiles frees the memory of old spec files once a minute, of every
// organization, as the proxies of some may all have left.
func (p *ProxyConfigs) forgetFiles() {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	if now.Sub(p.forgotAt) <= filesKeptFor {
		return
	}
	p.forgotAt = now
	for _, c := range p.current {
		c.forgetFiles(now)
	}
}

// forgetFiles frees the memory of each spec file that no proxy was sent for a
// while. It leaves them for the next time while somebody reads one.
func (c *current) forgetFiles(now time.Time) {
	if c.filesMu.TryLock() {
		defer c.filesMu.Unlock()
		for version, used := range c.filesUsed {
			if now.Sub(used) > filesKeptFor {
				delete(c.files, version)
				delete(c.filesUsed, version)
			}
		}
	}
}

// make makes the config for proxies with some tags, nil when no proxy config is
// for them.
func (c *current) make(tags map[string]string) *proxies.Config {
	var fitting *ProxyConfig
	for i := range c.configs {
		// Two with as many tags are never both for one proxy: see Check.
		if config := &c.configs[i]; hasAll(tags, config.Tags) && (fitting == nil || len(config.Tags) > len(fitting.Tags)) {
			fitting = config
		}
	}
	if fitting == nil {
		return nil
	}
	written := fitting.Settings.file()
	written.APIs = map[string]fileAPI{}
	config := &proxies.Config{ProxyConfig: fitting.ID, Version: fitting.Version}
	size := 0
	for _, api := range c.apis {
		if !slices.ContainsFunc(api.Tags, func(wanted map[string]string) bool { return hasAll(tags, wanted) }) {
			continue
		}
		written.APIs[api.Name] = fileAPI{Hosts: api.Hosts, Spec: specName(api.SpecVersion)}
		if !slices.Contains(config.SpecVersions, api.SpecVersion) {
			config.SpecVersions = append(config.SpecVersions, api.SpecVersion)
			size += api.SpecSize
		}
	}
	config.Text = text(written)
	config.Hash = sha256.Sum256(fmt.Appendf(nil, "%s\n%s %d", config.Text, config.ProxyConfig, config.Version))
	if size += len(config.Text); size > mostSent {
		config.Problem = fmt.Sprintf("the config and its specs have %d MiB together, and a proxy takes at most %d: give some integrations tags that this proxy does not have", size>>20, mostSent>>20)
	}
	if same := c.byHash[config.Hash]; same != nil {
		return same
	}
	c.byHash[config.Hash] = config
	return config
}

// specName is the name of the file of a version of a spec. A version never
// changes, so two configs that name the same files are the same.
func specName(version uuid.UUID) string { return "specs/" + version.String() + ".yaml" }

// SpecFiles gives the files of the specs that a config names, by their names in
// it.
func (p *ProxyConfigs) SpecFiles(ctx context.Context, organization uuid.UUID, config *proxies.Config) (map[string][]byte, error) {
	c := p.currentOf(organization)
	c.filesMu.Lock()
	defer c.filesMu.Unlock()
	files := map[string][]byte{}
	for _, version := range config.SpecVersions {
		if c.files[version] == nil {
			file, err := p.store.ReadySpecFile(ctx, organization, version)
			if err != nil {
				return nil, err
			}
			c.files[version] = file
		}
		c.filesUsed[version] = p.now()
		files[specName(version)] = c.files[version]
	}
	return files, nil
}

// KnownIntegrations gives those of the IDs whose integrations a proxy with these
// tags knows, each with the names its config has for the apis.
func (p *ProxyConfigs) KnownIntegrations(ctx context.Context, organization uuid.UUID, tags map[string]string, ids []uuid.UUID) (map[uuid.UUID][]string, error) {
	return p.store.KnownIntegrations(ctx, organization, tags, ids)
}

// ChangedIntegrations tells which integrations were changed or deleted after a
// revision of the organization, and which revision it has now. With all, any of
// them may have changed. A change is remembered for an hour at least.
func (p *ProxyConfigs) ChangedIntegrations(ctx context.Context, organization uuid.UUID, after int64) (changed []uuid.UUID, all bool, now int64, err error) {
	return p.store.ChangedIntegrations(ctx, organization, after)
}
