package proxies

import (
	"context"
	"uuid"
)

// Rollout says how far a version of a proxy config reached the proxies that
// were sent it, of those seen in the last 7 days. It is counts, never a list,
// as there can be thousands (Peter, 2026-12-31, config page Q6).
type Rollout struct {
	// On run the version. Taking are connected, and were sent it and have not
	// answered, or still run an older one. NotConnected are not connected now,
	// whatever they run.
	On, Taking, NotConnected int
	// Failed are those connected that could not use what they were sent, by
	// the problem they gave.
	Failed map[string]int
	// Programs counts them by the version of the proxy program they run, ""
	// for one that said none.
	Programs map[string]int
}

// RolloutGroup is how many proxies of a proxy config are alike in all a
// Rollout counts them by.
type RolloutGroup struct {
	Connected     bool
	State         State
	ConfigVersion int
	Problem       string
	Program       string
	Count         int
}

// Rollout counts how far a version of a proxy config reached its proxies.
func (p *Proxies) Rollout(ctx context.Context, organization, proxyConfig uuid.UUID, version int) (Rollout, error) {
	now := p.now()
	groups, err := p.store.CountRollout(ctx, organization, proxyConfig, now.Add(-forgottenAfter), now.Add(-silentAfter))
	rollout := Rollout{Failed: map[string]int{}, Programs: map[string]int{}}
	for _, group := range groups {
		rollout.Programs[group.Program] += group.Count
		switch {
		case !group.Connected:
			rollout.NotConnected += group.Count
		case group.State == Failed && group.ConfigVersion == version:
			rollout.Failed[group.Problem] += group.Count
		case group.State == Applied && group.ConfigVersion == version:
			rollout.On += group.Count
		default:
			rollout.Taking += group.Count
		}
	}
	return rollout, err
}
