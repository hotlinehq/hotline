package lineage

import (
	"golang.org/x/tools/go/ssa"
)

// holders follows a span forwards, from where it is made to the records
// that hold it in their list of spans, and names their messages. The
// span lives in a local variable or a list element; the walk goes on
// through loads, lists, appends, calls and returns.
func (t *tracer) holders(span ssa.Value) []target {
	f := &forward{t: t, seen: map[ssa.Value]int{}}
	if ia, ok := span.(*ssa.IndexAddr); ok {
		f.on(ia.X, 0) // an element of a list of spans: follow the list
	}
	f.on(span, 0)
	return f.found
}

type forward struct {
	t     *tracer
	seen  map[ssa.Value]int // the smallest depth each value was reached at
	found []target
}

func (f *forward) on(v ssa.Value, depth int) {
	if v == nil || depth > maxDepth {
		return
	}
	if d, ok := f.seen[v]; ok && d <= depth {
		return
	}
	f.seen[v] = depth
	refs := v.Referrers()
	if refs == nil {
		return
	}
	next := depth + 1
	for _, ref := range *refs {
		switch ref := ref.(type) {
		case *ssa.Store:
			if ref.Val == v {
				f.storedInto(ref.Addr, next)
			}
		case *ssa.Call:
			f.passed(ref, v, next)
		case *ssa.Return:
			f.returned(ref, v, next)
		case *ssa.UnOp, *ssa.Phi, *ssa.Slice, *ssa.ChangeType, *ssa.MakeInterface, *ssa.Convert:
			if val, ok := ref.(ssa.Value); ok {
				f.on(val, next)
			}
		}
	}
}

// storedInto follows a span written somewhere: into a record's list of
// spans, which ends the walk, or into a variable or list, which goes on.
func (f *forward) storedInto(addr ssa.Value, depth int) {
	switch addr := addr.(type) {
	case *ssa.FieldAddr:
		name := typeName(addr.X.Type())
		rec, ok := f.t.rules.records[name]
		if ok && !rec.span && rec.spans == fieldOf(addr.X.Type(), addr.Field).Name() {
			f.found = append(f.found, target{recordType: name, event: eventOf(addr.X, rec)})
			return
		}
		f.on(addr, depth)
	case *ssa.IndexAddr:
		f.on(addr.X, depth)
	default:
		f.on(addr, depth)
	}
}

// passed follows a span handed to a call: into the module's own function
// that takes it, or into the result of append.
func (f *forward) passed(c *ssa.Call, v ssa.Value, depth int) {
	common := c.Common()
	if _, ok := common.Value.(*ssa.Builtin); ok {
		f.on(c, depth)
		return
	}
	for _, fn := range f.t.p.callees(c) {
		if !f.t.p.own(fn) {
			continue
		}
		for i := range fn.Params {
			if argument(common, i) == v {
				f.on(fn.Params[i], depth)
			}
		}
	}
}

// returned follows a span a function returns, into each caller.
func (f *forward) returned(r *ssa.Return, v ssa.Value, depth int) {
	for i, res := range r.Results {
		if res != v {
			continue
		}
		for _, site := range f.t.p.callers(r.Parent()) {
			call, ok := site.(*ssa.Call)
			if !ok {
				continue
			}
			if len(r.Results) == 1 {
				f.on(call, depth)
				continue
			}
			for _, ref := range *call.Referrers() {
				if e, ok := ref.(*ssa.Extract); ok && e.Index == i {
					f.on(e, depth)
				}
			}
		}
	}
}
