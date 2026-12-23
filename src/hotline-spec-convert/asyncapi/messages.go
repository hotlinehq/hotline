package asyncapi

import (
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"hotline-spec-convert/internal/yamldoc"
)

// matchMark names a message by a field (docs/spec-marks.md).
const matchMark = "x-hotline-match"

// operation is one of a call.
type operation struct {
	name string
	// marks are those of Hotline that the file has on it.
	marks    *yaml.Node
	fromApp  bool
	messages []*message
	// replies come from the other side.
	hasReply bool
	replies  []*message
}

// sent is a message, the side that sends it and the fields that name it, as text.
type sent struct {
	node    *yaml.Node
	fromApp bool
	names   string
}

// message is one of a call. Another call may need other fields to name it.
type message struct {
	// name is the one of the file until the message is written.
	name    string
	node    *yaml.Node
	fromApp bool
	// schema is where its payload is in the new file.
	schema        string
	correlationID *yaml.Node
	// marked says that the file itself marks what names the message.
	marked bool
	fields []*field
	// names are the fields by which it gets its name.
	names []*field
}

// addMessages gives a call the operations of its channels, and has each of their
// messages marked so that it gets its name.
func (c *converter) addMessages(one *call) {
	names := map[string]bool{}
	silent := map[*yaml.Node]bool{}
	for _, channel := range one.channels {
		silent[channel.node] = true
	}
	for _, given := range c.parts(part{c.root, "#"}.in("operations")) {
		channel := c.follow(given.in("channel"))
		if _, here := silent[channel.node]; !here {
			continue
		}
		silent[channel.node] = false
		if added := c.operation(one, given, channel, silent); added != nil {
			if slices.ContainsFunc(one.operations, added.saysTheSame) {
				c.counts[sameOperation]++
				continue
			}
			added.name = nameIn(names, given.name())
			one.operations = append(one.operations, added)
		}
	}
	for _, channel := range one.channels {
		if silent[channel.node] {
			c.counts[notNamed]++
		}
	}
	c.shareMessages(one, names)
	for _, fromApp := range []bool{true, false} {
		var side []*message
		for _, operation := range one.operations {
			for _, list := range [][]*message{operation.messages, operation.replies} {
				for _, message := range list {
					if message.fromApp == fromApp {
						side = append(side, message)
					}
				}
			}
		}
		c.name(side)
	}
	for _, operation := range one.operations {
		for _, message := range slices.Concat(operation.messages, operation.replies) {
			c.write(message)
		}
	}
}

func (o *operation) saysTheSame(other *operation) bool {
	return o.fromApp == other.fromApp && o.hasReply == other.hasReply && slices.Equal(o.messages, other.messages) && slices.Equal(o.replies, other.replies)
}

// operation reads one operation, nil when it says nothing.
func (c *converter) operation(one *call, given, channel part, silent map[*yaml.Node]bool) *operation {
	action := yamldoc.ValueOf(given.node, "action")
	if action == nil || action.Value != "send" && action.Value != "receive" {
		c.problem("the action of the operation %s must be send or receive", given.name())
		return nil
	}
	read := &operation{marks: given.node, fromApp: action.Value == "receive"}
	read.messages = c.messagesOf(one, given, channel, read.fromApp)
	for _, from := range append(c.listed(given.in("traits")), given) {
		if ways := c.listed(from.in("security")); len(ways) > 0 {
			// It is for this operation, so another may do without.
			one.allowed, one.open = append(one.allowed, ways...), true
		}
	}
	reply := c.follow(given.in("reply"))
	if reply.node == nil {
		return read
	}
	from := c.follow(reply.in("channel"))
	if from.node != nil && !slices.ContainsFunc(one.channels, func(other part) bool { return other.node == from.node }) {
		c.problem("the reply of the operation %s comes on another address, and a WebSocket has one", given.name())
		return nil
	}
	if from.node != nil {
		silent[from.node] = false
	}
	read.hasReply = true
	read.replies = c.messagesOf(one, reply, from, !read.fromApp)
	return read
}

// messagesOf are the messages of an operation or a reply: all of its channel when
// it lists none. A message that no name can be given to is left out.
func (c *converter) messagesOf(call *call, from, channel part, fromApp bool) []*message {
	given := c.listed(from.in("messages"))
	if yamldoc.ValueOf(from.node, "messages") == nil {
		given = c.parts(channel.in("messages"))
	}
	var messages []*message
	for _, one := range given {
		read, known := call.messages[sent{node: one.node, fromApp: fromApp}]
		if !known {
			read = c.message(one, fromApp)
			call.messages[sent{node: one.node, fromApp: fromApp}] = read
		}
		if read != nil && !slices.Contains(messages, read) {
			messages = append(messages, read)
		}
	}
	return messages
}

// message reads one message, nil for one that is no JSON object.
func (c *converter) message(from part, fromApp bool) *message {
	contentType := yamldoc.ValueOf(c.withTraits(from, "contentType").node, "contentType")
	if contentType == nil {
		contentType = yamldoc.ValueOf(c.root, "defaultContentType")
	}
	payload := c.follow(from.in("payload"))
	schema := c.follow(jsonSchemaIn(payload))
	if contentType != nil && !isJSON(contentType.Value) || payload.node == nil || c.isNoObject(schema.node) {
		c.counts[notObject]++
		return nil
	}
	if format := formatOf(payload); !isJSONSchema(format) {
		c.problem("the payload of the message %s is written as %s, and Hotline reads JSON Schema", from.name(), format)
		return nil
	}
	read := &message{name: from.name(), node: from.node, fromApp: fromApp, schema: c.newPlace(schema, from.name())}
	read.marked = c.mayMark && c.isMarked(schema.node, map[*yaml.Node]bool{})
	read.fields = c.fieldsOf(schema.node)
	if given := c.follow(c.withTraits(from, "correlationId").in("correlationId")); given.node != nil {
		location := yamldoc.ValueOf(given.node, "location")
		if location != nil && strings.HasPrefix(location.Value, "$message.header") {
			c.counts[inHeaders]++
		} else {
			read.correlationID = given.node
		}
	}
	return read
}

// isNoObject says that a payload is surely something else, such as a text.
func (c *converter) isNoObject(schema *yaml.Node) bool {
	if kinds := yamldoc.ValueOf(schema, "type"); kinds != nil {
		return kinds.Value != "object" && !slices.ContainsFunc(kinds.Content, func(kind *yaml.Node) bool { return kind.Value == "object" })
	}
	values := c.valuesOf(schema, true)
	return len(values) > 0 && !slices.ContainsFunc(values, func(value *yaml.Node) bool { return value.Kind == yaml.MappingNode })
}

func isJSON(contentType string) bool {
	kind, _, _ := strings.Cut(contentType, ";")
	kind = strings.TrimSpace(kind)
	return strings.HasSuffix(kind, "/json") || strings.HasSuffix(kind, "+json")
}

// withTraits is the message itself when it has a key, and otherwise the last of its
// traits that has it.
func (c *converter) withTraits(from part, key string) part {
	if yamldoc.ValueOf(from.node, key) != nil {
		return from
	}
	for _, trait := range slices.Backward(c.listed(from.in("traits"))) {
		if yamldoc.ValueOf(trait.node, key) != nil {
			return trait
		}
	}
	return from
}

// shareMessages gives a message that several operations have an operation of its
// own, as a message belongs to one (Peter, 2026-11-21, Q8). An operation whose
// replies are all shared still waits for one.
func (c *converter) shareMessages(to *call, names map[string]bool) {
	uses := map[*message]int{}
	var all []*message
	for _, operation := range to.operations {
		for _, one := range slices.Concat(operation.messages, operation.replies) {
			if uses[one]++; uses[one] == 1 {
				all = append(all, one)
			}
		}
	}
	shared := func(one *message) bool { return uses[one] > 1 }
	var own []*operation
	for _, one := range all {
		if shared(one) {
			c.counts[ownOperation]++
			own = append(own, &operation{marks: yamldoc.NewMap(), name: nameIn(names, one.name), fromApp: one.fromApp, messages: []*message{one}})
		}
	}
	for _, operation := range to.operations {
		operation.messages = slices.DeleteFunc(operation.messages, shared)
		operation.replies = slices.DeleteFunc(operation.replies, shared)
	}
	to.operations = slices.DeleteFunc(append(to.operations, own...), func(o *operation) bool { return len(o.messages)+len(o.replies) == 0 })
}

// isMarked says whether a schema, or one it leads to, has a mark already.
func (c *converter) isMarked(schema *yaml.Node, seen map[*yaml.Node]bool) bool {
	schema = c.schemaOf(schema)
	if schema == nil || seen[schema] {
		return false
	}
	seen[schema] = true
	return yamldoc.ValueOf(schema, matchMark) != nil ||
		slices.ContainsFunc(yamldoc.SchemasIn(schema), func(one *yaml.Node) bool { return c.isMarked(one, seen) })
}

// write gives a message its name in the new file, and has it there. One that has
// the same fields to name it in several calls is there once.
func (c *converter) write(one *message) {
	key := sent{one.node, one.fromApp, ""}
	for _, field := range one.names {
		key.names += field.path + " " + field.values[0] + "\n"
	}
	if name, known := c.written[key]; known {
		one.name = name
		return
	}
	if c.sides[sent{node: one.node, fromApp: !one.fromApp}] {
		c.counts[bothSides]++
		one.name += "." + actionOf(one.fromApp)
	}
	c.sides[sent{node: one.node, fromApp: one.fromApp}] = true
	one.name = nameIn(c.messageNames, one.name)
	c.written[key] = one.name

	written := yamldoc.NewMap()
	copyKeys(written, one.node)
	payload := sharedSchemas + one.schema
	if len(one.names) > 0 {
		payload = sharedSchemas + c.namedSchema(one)
	}
	yamldoc.Add(written, "payload", reference(payload))
	yamldoc.Add(written, "correlationId", one.correlationID)
	yamldoc.Add(c.messages, one.name, written)
}

// namedSchema is the payload of a message with the marks that name it. They are in
// a schema of their own, as others may use that of the payload.
func (c *converter) namedSchema(one *message) string {
	schema := yamldoc.NewMap()
	yamldoc.Add(schema, "allOf", yamldoc.NewList(reference(sharedSchemas+one.schema)))
	for _, field := range one.names {
		inside := schema
		for name := range slices.Values(field.way) {
			properties := yamldoc.ValueOf(inside, "properties")
			if properties == nil {
				properties = yamldoc.NewMap()
				yamldoc.Add(inside, "properties", properties)
			}
			inside = yamldoc.ValueOf(properties, name)
			if inside == nil {
				inside = yamldoc.NewMap()
				yamldoc.Add(properties, name, inside)
			}
		}
		c.counts[marks]++
		if !field.required {
			c.counts[mayBeMissing]++
		}
		yamldoc.Add(inside, "const", field.fixed)
		yamldoc.Add(inside, matchMark, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
	}
	name := nameIn(c.schemaNames, one.name+".message")
	yamldoc.Add(c.schemas, name, schema)
	return name
}

func actionOf(fromApp bool) string {
	if fromApp {
		return "receive"
	}
	return "send"
}

// operationsOf writes the operations of a call, nil when it has none.
func operationsOf(one *call) *yaml.Node {
	if len(one.operations) == 0 {
		return nil
	}
	operations := yamldoc.NewMap()
	for _, operation := range one.operations {
		written := yamldoc.NewMap()
		copyKeys(written, operation.marks)
		yamldoc.Add(written, "action", yamldoc.Text(actionOf(operation.fromApp)))
		yamldoc.Add(written, "messages", references(operation.messages))
		if operation.hasReply {
			reply := yamldoc.NewMap()
			yamldoc.Add(reply, "messages", references(operation.replies))
			yamldoc.Add(written, "reply", reply)
		}
		yamldoc.Add(operations, operation.name, written)
	}
	written := yamldoc.NewMap()
	yamldoc.Add(written, "operations", operations)
	return written
}

func references(messages []*message) *yaml.Node {
	all := yamldoc.NewList()
	for _, one := range messages {
		all.Content = append(all.Content, reference("#/components/x-async-api/messages/"+one.name))
	}
	return all
}

func reference(to string) *yaml.Node {
	written := yamldoc.NewMap()
	yamldoc.Add(written, "$ref", yamldoc.Text(to))
	return written
}
