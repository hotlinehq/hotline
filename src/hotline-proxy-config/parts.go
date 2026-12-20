package proxyconfig

// Parts is a set of the parts of a call that an api checks against its
// spec.
type Parts uint16

// The parts a call is checked in, written in the config's checks list.
const (
	PartPath Parts = 1 << iota
	PartQuery
	PartHeaders
	PartCookies
	PartBody
	PartStatus
	PartResponseHeaders
	PartResponseBody
	// PartMessages are the messages of a WebSocket session (Peter,
	// 2026-11-19, WebSocket slice 2, Q27).
	PartMessages

	// AllParts is every part, which is what leaving checks out means.
	AllParts = PartPath | PartQuery | PartHeaders | PartCookies | PartBody |
		PartStatus | PartResponseHeaders | PartResponseBody | PartMessages
	// RequestParts and ResponseParts are the parts of each side.
	RequestParts  = PartPath | PartQuery | PartHeaders | PartCookies | PartBody
	ResponseParts = PartStatus | PartResponseHeaders | PartResponseBody
)

// namedPart is a part a checks entry may name.
type namedPart struct {
	name string
	part Parts
}

// namedParts are the parts a checks entry may name, in the order the
// config's reference lists them.
func namedParts() []namedPart {
	return []namedPart{
		{"path", PartPath},
		{"query", PartQuery},
		{"headers", PartHeaders},
		{"cookies", PartCookies},
		{"body", PartBody},
		{"status", PartStatus},
		{"response-headers", PartResponseHeaders},
		{"response-body", PartResponseBody},
		{"messages", PartMessages},
	}
}

// partNamed finds the part a checks entry names.
func partNamed(name string) (Parts, bool) {
	for _, n := range namedParts() {
		if n.name == name {
			return n.part, true
		}
	}
	return 0, false
}

// checkNames are the names a checks entry may use.
func checkNames() []string {
	names := make([]string, len(namedParts()))
	for i, n := range namedParts() {
		names[i] = n.name
	}
	return names
}

// Has says whether every part of p2 is in p.
func (p Parts) Has(p2 Parts) bool { return p&p2 == p2 }

// Any says whether some part of p2 is in p.
func (p Parts) Any(p2 Parts) bool { return p&p2 != 0 }
