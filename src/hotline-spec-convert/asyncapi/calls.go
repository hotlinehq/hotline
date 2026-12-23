package asyncapi

import (
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"hotline-spec-convert/internal/yamldoc"
)

// call is one address that an app connects to. Channels with the same address are
// one call.
type call struct {
	path     string
	channels []part
	servers  []*yaml.Node
	params   []*param
	// allowed are the ways to log in, one of which is enough; open says that a
	// server needs none.
	allowed []part
	open    bool
	// messages are nil for those that are left out.
	messages map[sent]*message
	// operations are those of all channels.
	operations []*operation
}

// param is something that is in the address, a query or a header.
type param struct {
	name, in string
	// marks are those of Hotline that the file has on it.
	marks *yaml.Node
	// schemas are what the channels say of it, which may differ.
	schemas []*yaml.Node
	// neededBy are the channels that need it: it is required when all do.
	neededBy map[*yaml.Node]bool
}

// calls gives the calls of the file, in its order.
func (c *converter) calls() []*call {
	var calls []*call
	for _, channel := range c.parts(part{c.root, "#"}.in("channels")) {
		servers := c.webSockets(channel)
		if len(servers) == 0 {
			c.counts[notWebSocket]++
			continue
		}
		for _, server := range servers {
			path := c.pathOf(server, channel)
			if path == "" || strings.ContainsAny(path, "?#") {
				c.problem("the channel %s needs an address that is a path, without a query", channel.name())
				continue
			}
			at := slices.IndexFunc(calls, func(one *call) bool { return one.path == path })
			if at < 0 {
				at = len(calls)
				calls = append(calls, &call{path: path, messages: map[sent]*message{}})
			}
			calls[at].add(c, channel, server)
		}
	}
	if len(calls) == 0 && len(c.problems) == 0 {
		c.problem("the file has no channel with a ws or wss server, and Hotline reads messages of WebSockets only")
	}
	return calls
}

// webSockets are the servers of a channel that speak WebSocket: all of the file
// when the channel names none.
func (c *converter) webSockets(channel part) []part {
	servers := c.listed(channel.in("servers"))
	if len(servers) == 0 {
		servers = c.parts(part{c.root, "#"}.in("servers"))
	}
	return slices.DeleteFunc(servers, func(server part) bool {
		protocol := yamldoc.ValueOf(server.node, "protocol")
		return protocol == nil || protocol.Value != "ws" && protocol.Value != "wss"
	})
}

// pathOf puts a server's pathname before the address of a channel, and is empty
// when there is neither. Files often write the whole path in both, and no vendor's
// path is the same path twice.
func (c *converter) pathOf(server, channel part) string {
	pathname, address := yamldoc.ValueOf(server.node, "pathname"), yamldoc.ValueOf(channel.node, "address")
	switch {
	case address != nil && address.Tag != "!!null":
	case pathname == nil:
		return ""
	default:
		c.counts[noAddress]++
		address = yamldoc.Text("/")
	}
	after := "/" + strings.TrimPrefix(address.Value, "/")
	if pathname == nil {
		return after
	}
	before := "/" + strings.Trim(pathname.Value, "/")
	switch {
	case before == "/":
		return after
	case before == after:
		c.counts[samePath]++
		return after
	case after == "/":
		return before
	}
	return before + after
}

func (one *call) add(c *converter, channel, server part) {
	if !slices.ContainsFunc(one.channels, func(other part) bool { return other.node == channel.node }) {
		one.channels = append(one.channels, channel)
	}
	one.addParams(c, channel, server)
	one.servers = onlyOnce(append(one.servers, serverOf(c, server)))
	ways := c.listed(server.in("security"))
	one.allowed = append(one.allowed, ways...)
	one.open = one.open || len(ways) == 0
}

// serverOf writes a server as OpenAPI does. Its path is in the call.
func serverOf(c *converter, server part) *yaml.Node {
	scheme := "https://"
	if yamldoc.ValueOf(server.node, "protocol").Value == "ws" {
		scheme = "http://"
	}
	written := yamldoc.NewMap()
	host := ""
	if given := yamldoc.ValueOf(server.node, "host"); given != nil {
		host = given.Value
	}
	yamldoc.Add(written, "url", yamldoc.Text(scheme+host))
	copyKeys(written, server.node)
	variables := yamldoc.NewMap()
	for _, one := range c.parts(server.in("variables")) {
		variable := yamldoc.NewMap()
		copyKeys(variable, one.node, "enum", "default")
		if yamldoc.ValueOf(variable, "default") == nil {
			// OpenAPI needs one, and AsyncAPI does not.
			value := one.name()
			if values := yamldoc.ValueOf(variable, "enum"); values != nil && len(values.Content) > 0 {
				value = values.Content[0].Value
			}
			yamldoc.Add(variable, "default", yamldoc.Text(value))
		}
		if strings.Contains(host, "{"+one.name()+"}") {
			yamldoc.Add(variables, one.name(), variable)
		}
	}
	if len(variables.Content) > 0 {
		yamldoc.Add(written, "variables", variables)
	}
	return written
}

// onlyOnce leaves out what is written the same way before.
func onlyOnce(nodes []*yaml.Node) []*yaml.Node {
	written := map[string]bool{}
	var once []*yaml.Node
	for _, node := range nodes {
		if text := textOf(node); !written[text] {
			written[text] = true
			once = append(once, node)
		}
	}
	return once
}

// textOf is a value as text, to compare it: the same for "a" and a.
func textOf(node *yaml.Node) string {
	var value any
	// A value read from a file can be read and written again. If not, its text is
	// the same as that of others like it, so they count as the same.
	_ = node.Decode(&value)
	text, _ := yaml.Marshal(value)
	return string(text)
}

var inBrackets = regexp.MustCompile(`\{([^{}]+)\}`)

func (one *call) addParams(c *converter, channel, server part) {
	for _, found := range inBrackets.FindAllStringSubmatch(one.path, -1) {
		given := c.follow(channel.in("parameters").in(found[1]))
		if given.node == nil {
			given = c.follow(server.in("variables").in(found[1]))
		}
		schema := yamldoc.NewMap()
		yamldoc.Add(schema, "type", yamldoc.Text("string"))
		yamldoc.Add(schema, "enum", yamldoc.ValueOf(given.node, "enum"))
		added := one.param(found[1], "path", schema)
		copyKeys(added.marks, given.node)
		added.neededBy[channel.node] = true
	}
	binding := c.follow(c.follow(channel.in("bindings")).in("ws"))
	for _, from := range []struct{ key, in string }{{"query", "query"}, {"headers", "header"}} {
		all := c.follow(binding.in(from.key))
		needed := yamldoc.ValueOf(all.node, "required")
		for name, schema := range yamldoc.All(c.follow(all.in("properties")).node) {
			added := one.param(name, from.in, schema)
			// OpenAPI has these marks beside the schema.
			for _, mark := range []string{"x-hotline-redact", "x-hotline-record"} {
				if value := yamldoc.Take(schema, mark); value != nil && yamldoc.ValueOf(added.marks, mark) == nil {
					yamldoc.Add(added.marks, mark, value)
				}
			}
			if needed != nil && slices.ContainsFunc(needed.Content, func(one *yaml.Node) bool { return one.Value == name }) {
				added.neededBy[channel.node] = true
			}
		}
	}
}

// param is the parameter of that name, with one more schema.
func (one *call) param(name, in string, schema *yaml.Node) *param {
	at := slices.IndexFunc(one.params, func(other *param) bool { return other.name == name && other.in == in })
	if at < 0 {
		at = len(one.params)
		one.params = append(one.params, &param{name: name, in: in, marks: yamldoc.NewMap(), neededBy: map[*yaml.Node]bool{}})
	}
	one.params[at].schemas = onlyOnce(append(one.params[at].schemas, schema))
	return one.params[at]
}

// pathItem writes a call, and adds to schemes the ways to log in that it names.
// hosts are the servers of all calls.
func (c *converter) pathItem(one *call, hosts []*yaml.Node, schemes *yaml.Node) *yaml.Node {
	get := yamldoc.NewMap()
	for _, channel := range one.channels {
		copyKeys(get, channel.node)
	}
	yamldoc.Add(get, "security", c.security(one, schemes))
	params := yamldoc.NewList()
	for _, param := range one.params {
		written := yamldoc.NewMap()
		yamldoc.Add(written, "name", yamldoc.Text(param.name))
		yamldoc.Add(written, "in", yamldoc.Text(param.in))
		if len(param.neededBy) == len(one.channels) {
			yamldoc.Add(written, "required", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
		}
		schema := param.schemas[0]
		if len(param.schemas) > 1 {
			schema = yamldoc.NewMap()
			yamldoc.Add(schema, "anyOf", yamldoc.NewList(param.schemas...))
		}
		c.schema(schema)
		yamldoc.Add(written, "schema", schema)
		copyKeys(written, param.marks)
		params.Content = append(params.Content, written)
	}
	if len(params.Content) > 0 {
		yamldoc.Add(get, "parameters", params)
	}
	answers := yamldoc.NewMap()
	yamldoc.Add(answers, "101", yamldoc.NewMap())
	yamldoc.Add(get, "responses", answers)
	yamldoc.Add(get, "x-async-api", operationsOf(one))
	item := yamldoc.NewMap()
	if len(one.servers) < len(hosts) {
		yamldoc.Add(item, "servers", yamldoc.NewList(one.servers...))
	}
	yamldoc.Add(item, "get", get)
	return item
}

// security is the ways to log in that OpenAPI can say, nil when there is none.
func (c *converter) security(one *call, schemes *yaml.Node) *yaml.Node {
	allowed := yamldoc.NewList()
	for _, way := range one.allowed {
		scheme := yamldoc.NewMap()
		kind := yamldoc.ValueOf(way.node, "type")
		switch {
		case kind != nil && kind.Value == "httpApiKey":
			yamldoc.Add(scheme, "type", yamldoc.Text("apiKey"))
			copyKeys(scheme, way.node, "name", "in")
		case kind != nil && (kind.Value == "http" || kind.Value == "openIdConnect" || kind.Value == "oauth2"):
			copyKeys(scheme, way.node, "type", "scheme", "bearerFormat", "openIdConnectUrl", "flows")
			for _, flow := range yamldoc.All(yamldoc.ValueOf(scheme, "flows")) {
				if scopes := yamldoc.Take(flow, "availableScopes"); scopes != nil {
					yamldoc.Add(flow, "scopes", scopes)
				}
			}
		default:
			// It is in the messages, or below HTTP, where OpenAPI has no words.
			one.open = true
			continue
		}
		name, known := c.schemes[way.node]
		if !known {
			name = nameIn(c.schemeNames, way.name())
			c.schemes[way.node] = name
			yamldoc.Add(schemes, name, scheme)
		}
		need := yamldoc.NewMap()
		yamldoc.Add(need, name, yamldoc.NewList())
		allowed.Content = append(allowed.Content, need)
	}
	if len(allowed.Content) == 0 {
		return nil
	}
	if one.open {
		allowed.Content = append(allowed.Content, yamldoc.NewMap())
	}
	allowed.Content = onlyOnce(allowed.Content)
	return allowed
}
