package lineage

import (
	"go/token"
	"go/types"
	"slices"
	"sort"

	"golang.org/x/tools/go/ssa"
)

// maxDepth stops a walk that goes too far back, so one long chain cannot
// stall the run. A value cut there shows as a source named "too far back".
const maxDepth = 40

// walk follows one value backwards: through assignments, the callers of
// a function, the writes of a struct field, the returns of a call, until
// it reaches values it cannot see past. stop is asked first at every
// value, and ends the walk there when it says so; reach gets each value
// the walk cannot see past.
type walk struct {
	p     *program
	rules Rules
	// seen holds the smallest depth each step was reached at: a step
	// reached again closer to the start is walked again, so what a walk
	// finds does not depend on the order it goes in.
	seen  map[step]int
	stop  func(v ssa.Value) bool
	reach func(v ssa.Value)
	// cut holds the steps beyond maxDepth.
	cut map[step]bool
	// joined says the walk went through an operation such as "a" + b, so
	// a constant it found is only part of the value.
	joined bool
}

// step is one value on a walk, with the calls the walk went into to
// reach it: when the walk goes into a function's returns from a call, it
// comes back out of that function's parameters through the same call
// only, not through every caller.
type step struct {
	v     ssa.Value
	calls calls
}

// maxCalls is how many calls a walk keeps track of. Keeping a few lets a
// helper that calls another helper still come back out to its own
// caller; keeping all of them made the number of steps explode.
const maxCalls = 3

// calls are the calls a walk went into, the latest last. Past maxCalls
// the oldest is dropped, and the walk then leaves that function through
// every caller.
type calls struct {
	list [maxCalls]ssa.CallInstruction
	n    int
}

func (c calls) push(call ssa.CallInstruction) calls {
	if c.n == maxCalls {
		copy(c.list[:], c.list[1:])
		c.n--
		c.list[c.n] = nil
	}
	c.list[c.n] = call
	c.n++
	return c
}

// pop is the latest call, and the calls before it.
func (c calls) pop() (ssa.CallInstruction, calls) {
	if c.n == 0 {
		return nil, c
	}
	c.n--
	last := c.list[c.n]
	c.list[c.n] = nil
	return last, c
}

func newWalk(p *program, rules Rules) *walk {
	return &walk{
		p: p, rules: rules, seen: map[step]int{}, cut: map[step]bool{},
		stop: func(ssa.Value) bool { return false }, reach: func(ssa.Value) {},
	}
}

// cutOff says whether some value lies beyond maxDepth on every way the
// walk reached it.
func (w *walk) cutOff() bool {
	for s := range w.cut {
		if _, ok := w.seen[s]; !ok {
			return true
		}
	}
	return false
}

func (w *walk) back(v ssa.Value, depth int) {
	w.backIn(v, depth, calls{})
}

func (w *walk) backIn(v ssa.Value, depth int, ctx calls) {
	if v == nil {
		return
	}
	at := step{v, ctx}
	if depth > maxDepth {
		w.cut[at] = true
		return
	}
	if d, ok := w.seen[at]; ok && d <= depth {
		return
	}
	w.seen[at] = depth
	if w.stop(v) {
		return
	}
	next := depth + 1
	switch v := v.(type) {
	case *ssa.Parameter:
		w.parameter(v, next, ctx)
	case *ssa.FreeVar:
		w.freeVar(v, next, ctx)
	case *ssa.Phi:
		w.all(v.Edges, next, ctx)
	case *ssa.UnOp:
		w.unOp(v, next, ctx)
	case *ssa.Field:
		w.field(v, v.X, v.Field, next, ctx)
	case *ssa.FieldAddr:
		w.field(v, v.X, v.Field, next, ctx)
	case *ssa.Call:
		w.call(v, 0, next, ctx)
	case *ssa.Extract:
		w.extract(v, next, ctx)
	case *ssa.Alloc:
		w.all(stored(v), next, ctx)
	case *ssa.MakeMap:
		w.all(w.p.mapUpdates[v], next, calls{})
	case *ssa.Lookup:
		w.lookup(v, next, ctx)
	case *ssa.BinOp:
		w.joined = true
		w.all([]ssa.Value{v.X, v.Y}, next, ctx)
	case *ssa.Global:
		w.global(v, next, ctx)
	case *ssa.Range:
		w.backIn(v.X, next, ctx)
	case *ssa.Next:
		w.backIn(v.Iter, next, ctx)
	case *ssa.Const, *ssa.Function, *ssa.MakeClosure, *ssa.MakeSlice, *ssa.MakeChan:
		w.reach(v)
	default:
		// Conversions, slicing, indexing and interface changes keep the
		// value: follow their operand.
		if x := operand(v); x != nil {
			w.backIn(x, next, ctx)
			return
		}
		w.reach(v)
	}
}

func (w *walk) all(vs []ssa.Value, depth int, ctx calls) {
	for _, v := range vs {
		w.backIn(v, depth, ctx)
	}
}

// parameter goes on into the argument every caller passes. A function
// no code of the module calls, such as a handler the standard library
// calls, is where the value comes in.
func (w *walk) parameter(v *ssa.Parameter, depth int, ctx calls) {
	fn := v.Parent()
	i := paramIndex(fn, v)
	if last, before := ctx.pop(); last != nil && slices.Contains(w.p.callees(last), fn) {
		w.backIn(argument(last.Common(), i), depth, before)
		return
	}
	sites := w.p.callers(fn)
	if len(sites) == 0 {
		w.reach(v)
		return
	}
	for _, site := range sites {
		if arg := argument(site.Common(), i); arg != nil {
			w.backIn(arg, depth, calls{})
		}
	}
}

// freeVar goes on into the value each closure of the function captured.
func (w *walk) freeVar(v *ssa.FreeVar, depth int, ctx calls) {
	fn := v.Parent()
	i := 0
	for i < len(fn.FreeVars) && fn.FreeVars[i] != v {
		i++
	}
	made := w.p.closures[fn]
	if len(made) == 0 {
		w.reach(v)
	}
	for _, c := range made {
		if i < len(c.Bindings) {
			w.backIn(c.Bindings[i], depth, calls{})
		}
	}
}

func (w *walk) unOp(v *ssa.UnOp, depth int, ctx calls) {
	if v.Op != token.MUL {
		// A channel receive or arithmetic: the operand is the source.
		w.backIn(v.X, depth, ctx)
		return
	}
	switch addr := v.X.(type) {
	case *ssa.FieldAddr:
		w.field(v, addr.X, addr.Field, depth, ctx)
	case *ssa.Global:
		w.global(addr, depth, ctx)
	default:
		w.backIn(v.X, depth, ctx)
	}
}

// field goes on into every value the module stores into field i of the
// struct x. A field of another module, or one the module never writes
// (such as one filled by a decoder), is where the value comes from,
// unless the rules say values pass through it, as through a URL's parts:
// then the walk goes on into the struct.
func (w *walk) field(v, x ssa.Value, i, depth int, ctx calls) {
	f := fieldOf(x.Type(), i)
	stores := w.p.fieldStores[f]
	switch {
	case f.Pkg() != nil && w.p.ownPath(f.Pkg().Path()) && len(stores) > 0:
		w.all(stores, depth, calls{}) // the stores sit elsewhere, outside this call
	case w.rules.follows(fieldName(x.Type(), i)):
		w.backIn(x, depth, ctx)
	default:
		w.reach(v)
	}
}

func (w *walk) global(g *ssa.Global, depth int, ctx calls) {
	stores := w.p.globalStores[g]
	if len(stores) == 0 {
		w.reach(g)
		return
	}
	w.all(stores, depth, calls{})
}

func (w *walk) lookup(v *ssa.Lookup, depth int, ctx calls) {
	if _, ok := v.X.Type().Underlying().(*types.Map); !ok {
		w.backIn(v.X, depth, ctx) // a byte of a string
		return
	}
	updates := w.p.mapUpdates[mapHome(v.X)]
	if len(updates) == 0 {
		w.backIn(v.X, depth, ctx)
		return
	}
	w.all(updates, depth, calls{})
}

func (w *walk) extract(v *ssa.Extract, depth int, ctx calls) {
	switch t := v.Tuple.(type) {
	case *ssa.Call:
		w.call(t, v.Index, depth, ctx)
	default:
		w.backIn(v.Tuple, depth, ctx)
	}
}

// call goes on into what the module's own functions return. A call of
// another module's function is where the value comes from, unless the
// rules say the value passes through it: then the walk goes on into its
// arguments.
func (w *walk) call(c *ssa.Call, result, depth int, ctx calls) {
	common := c.Common()
	if b, ok := common.Value.(*ssa.Builtin); ok && b.Name() != "recover" {
		w.all(common.Args, depth, ctx)
		return
	}
	var own []*ssa.Function
	for _, fn := range w.p.callees(c) {
		if w.p.own(fn) {
			own = append(own, fn)
		}
	}
	if len(own) > 0 {
		for _, fn := range own {
			w.returns(fn, result, depth, ctx.push(c))
		}
		return
	}
	if w.rules.follows(calleeName(common)) {
		if common.IsInvoke() {
			w.backIn(common.Value, depth, ctx)
		}
		w.all(common.Args, depth, ctx)
		return
	}
	w.reach(c)
}

func (w *walk) returns(fn *ssa.Function, result, depth int, ctx calls) {
	for _, b := range fn.Blocks {
		if r, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return); ok && result < len(r.Results) {
			w.backIn(r.Results[result], depth, ctx)
		}
	}
}

// stored lists the values written into a local variable, or into the
// elements and fields of one.
func stored(a *ssa.Alloc) []ssa.Value {
	var vals []ssa.Value
	for _, ref := range *a.Referrers() {
		switch ref := ref.(type) {
		case *ssa.Store:
			if ref.Addr == a {
				vals = append(vals, ref.Val)
			}
		case *ssa.IndexAddr:
			vals = append(vals, storedAt(ref)...)
		case *ssa.FieldAddr:
			vals = append(vals, storedAt(ref)...)
		}
	}
	return vals
}

func storedAt(addr ssa.Value) []ssa.Value {
	var vals []ssa.Value
	for _, ref := range *addr.Referrers() {
		if s, ok := ref.(*ssa.Store); ok && s.Addr == addr {
			vals = append(vals, s.Val)
		}
	}
	return vals
}

// operand is the value a conversion, slice, index or interface change
// is made from.
func operand(v ssa.Value) ssa.Value {
	switch v := v.(type) {
	case *ssa.Convert:
		return v.X
	case *ssa.ChangeType:
		return v.X
	case *ssa.ChangeInterface:
		return v.X
	case *ssa.MakeInterface:
		return v.X
	case *ssa.TypeAssert:
		return v.X
	case *ssa.Slice:
		return v.X
	case *ssa.SliceToArrayPointer:
		return v.X
	case *ssa.MultiConvert:
		return v.X
	case *ssa.Index:
		return v.X
	case *ssa.IndexAddr:
		return v.X
	}
	return nil
}

func paramIndex(fn *ssa.Function, v *ssa.Parameter) int {
	for i, p := range fn.Params {
		if p == v {
			return i
		}
	}
	return -1
}

// argument is the value a call passes for a function's parameter i. A
// call through an interface passes the receiver apart from the
// arguments.
func argument(c *ssa.CallCommon, i int) ssa.Value {
	if c.IsInvoke() {
		if i == 0 {
			return c.Value
		}
		i--
	}
	if i < 0 || i >= len(c.Args) {
		return nil
	}
	return c.Args[i]
}

func sortFuncs(fns []*ssa.Function) {
	sort.Slice(fns, func(i, j int) bool { return fns[i].String() < fns[j].String() })
}
