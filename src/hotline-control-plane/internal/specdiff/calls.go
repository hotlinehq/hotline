package specdiff

import (
	"regexp"
	"slices"
	"strings"

	"hotline-control-plane/internal/specs"
)

// document compares all of a spec.
func (c *comparer) document() {
	old, now := c.older.root, c.newer.root
	file := where{budget: c.budget, unit: c.file}
	for _, name := range either(old, now) {
		was, is := old.at(name), now.at(name)
		switch name {
		case "info":
			c.key(rule{inside: inInfo, noun: "about the API"}, file, name, was, is)
		case "paths":
			c.paths(was, is)
		case "webhooks":
			c.webhooks(was, is)
		case "components":
			// It is last, as it leaves out the shared paths that a path refers to.
		case "security":
			c.logins(file, was, is)
		case "tags":
			c.key(rule{as: listed, noun: "tag"}, file, name, was, is)
		case "servers":
			// A login that a server needs now breaks everybody.
			c.key(rule{inside: inServer, as: eitherShape(was, is), noun: "server", to: anybody}, where{budget: c.budget, unit: c.file, usedBy: anybody}, name, was, is)
		case "channels":
			c.key(rule{inside: inChannel, as: named, noun: "channel"}, file, name, was, is)
		case "operations":
			c.operations(was, is)
		default:
			c.key(rule{}, file, name, was, is)
		}
	}
	c.components(file, old.at("components"), now.at("components"))
}

// eitherShape is a map for the servers of AsyncAPI, and a list for those of OpenAPI.
func eitherShape(old, now *value) shape {
	if areAll(names, old, now) {
		return named
	}
	return listed
}

// components compares the shared parts that have the same name in both versions, for those
// that no call uses. Those that a call uses are compared for it too.
func (c *comparer) components(file where, old, now *value) {
	places := map[string]place{
		"schemas": inSchema, "responses": inResponse, "parameters": inParameter, "requestBodies": inBody, "headers": inParameter,
		"securitySchemes": inScheme, "mediaTypes": inMedia, "messages": inMessage, "channels": inChannel,
	}
	if !areAll(names, old, now) {
		c.key(rule{}, file, "components", old, now)
		return
	}
	for _, section := range either(old, now) {
		was, is := old.at(section), now.at(section)
		noun, known := nouns()[section]
		switch {
		case section == "x-async-api":
			c.key(rule{inside: inAsyncAPI, noun: "messages", hidden: true}, file, section, was, is)
			continue
		case !known || !areAll(names, was, is):
			c.key(rule{}, file, section, was, is)
			continue
		}
		for _, name := range either(was, is) {
			called := noun + " " + name
			old, now := was.at(name), is.at(name)
			if old == nil || now == nil {
				c.appeared(rule{inside: inSchema}, file, "the shared "+called, old, now)
				continue
			}
			if section == "pathItems" {
				if !c.items[old] && !c.items[now] {
					c.item(old, now, nil, called, func(method string) where { return file.in(called + " " + method) })
				}
				continue
			}
			c.share(places[section], where{budget: c.budget, unit: c.file}, called, old, now)
		}
	}
}

// call makes a call of the API, and gives where its changes go.
func (c *comparer) call(name string) where {
	one := call{name: cut(name, longestName), unit: &unit{}}
	c.calls = append(c.calls, one)
	return where{budget: c.budget, unit: one.unit, usedBy: anybody}
}

// inPath finds what stands for a value in a path.
func inPath() *regexp.Regexp { return regexp.MustCompile(`\{[^}]*\}`) }

// paths compares the calls of a spec. A path is the same when only the names of the values
// in it are others.
func (c *comparer) paths(old, now *value) {
	values := inPath()
	alike := map[string]string{}
	for _, path := range either(now, nil) {
		if old.at(path) == nil {
			alike[values.ReplaceAllString(path, "{}")] = path
		}
	}
	taken := map[string]bool{}
	for _, path := range either(old, nil) {
		to := path
		if other, has := alike[values.ReplaceAllString(path, "{}")]; has && now.at(path) == nil && !taken[other] {
			to = other
			taken[other] = true
		}
		c.path(path, to, old.at(path), now.at(to))
	}
	for _, path := range either(now, nil) {
		if old.at(path) == nil && !taken[path] {
			c.path(path, path, nil, now.at(path))
		}
	}
}

func (c *comparer) path(from, to string, old, now *value) {
	if strings.HasPrefix(from, "x-") || !areAll(names, old, now) {
		c.key(rule{}, where{budget: c.budget, unit: c.file}, from, old, now)
		return
	}
	names := map[string]string{}
	values := inPath()
	after := values.FindAllString(to, -1)
	for i, name := range values.FindAllString(from, -1) {
		names[strings.Trim(name, "{}")] = strings.Trim(after[i], "{}")
	}
	c.item(old, now, names, "path "+to, func(method string) where {
		at := c.call(method + " " + to)
		if from != to {
			at.tell(specs.Changed, nobody, "the names of values in the path changed", from, to)
		}
		return at
	})
}

func (c *comparer) webhooks(old, now *value) {
	for _, name := range either(old, now) {
		c.item(old.at(name), now.at(name), nil, "webhook "+name, func(method string) where {
			at := c.call("webhook " + name + " " + method)
			at.flipped = true
			return at
		})
	}
}

// item compares what is under one path. renamed are the values in the path that have
// another name now, and at gives where a call's changes go.
func (c *comparer) item(old, now *value, renamed map[string]string, called string, at func(method string) where) {
	c.items[c.older.find(old.reference())], c.items[c.newer.find(now.reference())] = true, true
	old, now = c.older.seen(old), c.newer.seen(now)
	if (old == nil) != (now == nil) && len(callsOf(old).names)+len(callsOf(now).names) == 0 {
		c.appeared(rule{inside: inPathItem}, where{budget: c.budget, unit: c.file}, called, old, now)
	}
	if old != nil && now != nil {
		c.part(inPathItem, where{budget: c.budget, unit: c.file}.in(called), old.without("$ref"), now.without("$ref"))
	}
	before, after := callsOf(old), callsOf(now)
	for _, method := range either(before, after) {
		was, is, call := before.at(method), after.at(method), at(method)
		switch {
		case was == nil:
			call.tell(specs.Added, nobody, "the call was added", "", "")
		case is == nil:
			gone(call, "the call was removed", was)
		default:
			before, after := scope{c.older.root, old, was}, scope{c.newer.root, now, is}
			if call.flipped {
				// The logins and servers of the file are for calls to the vendor.
				before.document, after.document = nil, nil
			}
			c.around(call, before, after, renamed)
			c.part(inOperation, call, was, is)
		}
	}
}

// callsOf are the calls under a path by their methods.
func callsOf(item *value) *value {
	calls := &value{kind: names, parts: map[string]*value{}}
	for _, method := range methods() {
		if call := item.at(method); call != nil && call.kind == names {
			calls.set(strings.ToUpper(method), call)
		}
	}
	others := item.at("additionalOperations")
	for _, method := range either(others, nil) {
		calls.set(method, others.at(method))
	}
	return calls
}

// scope is a call with what is around it, which counts where the call says nothing.
type scope struct{ document, item, call *value }

// nearest is what counts for a key.
func (s scope) nearest(key string) *value {
	for _, from := range []*value{s.call, s.item, s.document} {
		if says := from.at(key); says != nil {
			return says
		}
	}
	return nil
}

// around compares what a call may have from its path or the whole file.
func (c *comparer) around(at where, old, now scope, renamed map[string]string) {
	c.logins(at, old.nearest("security"), now.nearest("security"))
	c.key(rule{inside: inServer, as: listed, noun: "server"}, at, "servers", old.nearest("servers"), now.nearest("servers"))
	at = at.within(rule{to: senders}, "")
	before, after := parametersOf(c.older, old, renamed), parametersOf(c.newer, now, nil)
	for _, name := range either(before, after) {
		was, is := before.at(name), after.at(name)
		one := rule{inside: inParameter, removed: anybody}
		if c.newer.seen(is).at("required").isTrue() {
			one.added = narrower
		}
		if was != nil && is == nil {
			gone(at, "the "+name+" was removed", c.older.seen(was))
		} else {
			c.single(one, at, "the "+name, name, was, is)
		}
	}
}

// parametersOf are the parameters of a call with those of its path, by where they are
// and what they are called.
func parametersOf(document *document, of scope, renamed map[string]string) *value {
	all := &value{kind: names, parts: map[string]*value{}}
	for _, from := range []*value{of.item, of.call} {
		for _, one := range from.at("parameters").all() {
			document.spend(one)
			seen := document.seen(one)
			in, name := seen.at("in").string(), seen.at("name").string()
			if to := renamed[name]; in == "path" && to != "" {
				name = to
			}
			all.set(in+" parameter "+name, one)
		}
	}
	return all
}

// operation compares the parts of a call that have rules of their own.
func (c *comparer) operation(at where, old, now *value) {
	if body := c.newer.seen(now.at("requestBody")); old.at("requestBody") == nil && body.at("required").isTrue() {
		at.within(rule{to: senders}, "").tell(specs.Changed, narrower, "a request body is required now", "", "")
	}
	before, after := old.at("responses"), now.at("responses")
	for _, status := range either(before, after) {
		one := rule{inside: inResponse, to: readers}
		if strings.HasPrefix(status, "2") {
			one.removed = anybody
		}
		c.single(one, at, "answer "+status, "answer "+status, before.at(status), after.at(status))
	}
	calls, callsNow := old.at("callbacks"), now.at("callbacks")
	for _, name := range either(calls, callsNow) {
		was, is := c.older.seen(calls.at(name)), c.newer.seen(callsNow.at(name))
		if was == nil || is == nil {
			c.appeared(rule{inside: inPathItem, removed: anybody}, at, "callback "+name, was, is)
			continue
		}
		for _, address := range either(was, is) {
			c.item(was.at(address), is.at(address), nil, "callback "+name, func(method string) where {
				inside := at.in("callback " + name + " " + method)
				inside.flipped = !at.flipped
				return inside
			})
		}
	}
}

// logins compares the ways to log in. One of them is enough, and without any or with an
// empty one no login is needed.
func (c *comparer) logins(at where, old, now *value) {
	if c.isOver() {
		return
	}
	before, after := c.waysOf(old), c.waysOf(now)
	were, are := setOf(before), setOf(after)
	wasOpen, isOpen := were[""], are[""]
	switch {
	case wasOpen && !isOpen:
		at.tell(specs.Changed, anybody, "a login is needed now", "none", strings.Join(after, " or "))
	case !wasOpen && isOpen:
		at.tell(specs.Changed, nobody, "no login is needed now", strings.Join(before, " or "), "none")
	}
	for _, way := range before {
		if way != "" && !are[way] {
			breaks := anybody
			if isOpen {
				breaks = nobody
			}
			at.tell(specs.Removed, breaks, "a way to log in was removed", way, "")
		}
	}
	for _, way := range after {
		if way != "" && !were[way] {
			at.tell(specs.Added, nobody, "a way to log in was added", "", way)
		}
	}
	for _, way := range now.all() {
		for _, name := range way.names {
			was := c.older.root.at("components").at("securitySchemes").at(name)
			is := c.newer.root.at("components").at("securitySchemes").at(name)
			if was != nil && is != nil {
				c.share(inScheme, at, "login "+name, was, is)
			}
		}
	}
}

// waysOf are the ways to log in as texts, with an empty one when none is needed.
func (c *comparer) waysOf(security *value) []string {
	ways := []string{}
	for _, way := range security.all() {
		c.spend(way)
		var all []string
		for _, name := range way.names {
			var scopes []string
			for _, scope := range way.parts[name].all() {
				c.spend(scope)
				scopes = append(scopes, scope.text)
			}
			slices.Sort(scopes)
			if len(scopes) > 0 {
				name += " with " + strings.Join(scopes, ", ")
			}
			all = append(all, name)
		}
		slices.Sort(all)
		ways = append(ways, strings.Join(all, " and "))
	}
	if len(ways) == 0 {
		return []string{""}
	}
	return ways
}

// operations compares those of AsyncAPI, each of which is a call to the reader.
func (c *comparer) operations(old, now *value) {
	for _, name := range either(old, now) {
		at := c.call("operation " + name)
		was, is := old.at(name), now.at(name)
		switch {
		case was == nil:
			at.tell(specs.Added, nobody, "the operation was added", "", "")
		case is == nil:
			gone(at, "the operation was removed", was)
		default:
			c.part(inAsyncOperation, at, was, is)
		}
	}
}

// address compares where the channel of an operation is. The rest of a channel is compared
// apart from its operations, as each uses only some of its messages.
func (c *comparer) address(at where, old, now *value) {
	before, after := c.older.seen(old).at("address"), c.newer.seen(now).at("address")
	at.path = nameOf(now.reference())
	c.single(rule{changed: anybody}, at, "address", "", before, after)
}

// sending is where the parts of an operation are: the vendor sends what it calls send, and
// programs read it.
func (w where) sending(operation *value) where {
	if w.usedBy == nobody {
		return w
	}
	w.usedBy = readers
	if operation.at("action").string() == "receive" {
		w.usedBy = senders
	}
	return w
}

// anyLogin compares the logins of AsyncAPI, a list of which one is enough.
func (c *comparer) anyLogin(at where, old, now *value) {
	one := rule{inside: inScheme, as: listed, noun: "login"}
	if len(old.all()) == 0 {
		one.added = anybody
	}
	if len(now.all()) > 0 {
		one.removed = anybody
	}
	c.key(one, at, "security", old, now)
}

// messages compares those of a channel under the names they have in its operations, so that
// each change is told once.
func (c *comparer) messages(at where, old, now *value) {
	if !areAll(names, old, now) {
		c.key(rule{}, at, "messages", old, now)
		return
	}
	for _, name := range either(old, now) {
		was, is := old.at(name), now.at(name)
		if was == nil || is == nil {
			c.appeared(rule{inside: inMessage}, at, "message "+name, was, is)
			continue
		}
		c.share(inMessage, at, "message "+name, was, is)
	}
}

// withMessages gives an operation or a reply in both versions with its messages. One that
// lists none has all of its channel.
func (c *comparer) withMessages(at where, old, now *value) (before, after *value) {
	if (old.at("messages") == nil) != (now.at("messages") == nil) {
		at.tell(specs.Changed, nobody, "whether it lists its messages changed", "", "")
	}
	return c.older.withMessages(old), c.newer.withMessages(now)
}

func (d *document) withMessages(part *value) *value {
	channel := part.at("channel")
	messages := d.seen(channel).at("messages")
	if part.at("messages") != nil || messages == nil {
		return part
	}
	all := &value{kind: list}
	for _, name := range messages.names {
		reference := &value{kind: text, text: channel.reference() + "/messages/" + escaped(name)}
		one := &value{kind: names, parts: map[string]*value{}}
		one.set("$ref", reference)
		all.items = append(all.items, one)
	}
	d.spend(messages)
	full := part.without()
	full.set("messages", all)
	return full
}
