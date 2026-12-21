package lineage

import (
	"errors"
	"fmt"
	"go/types"
	"os"
	"slices"
	"strings"

	"golang.org/x/tools/go/callgraph"
	"golang.org/x/tools/go/callgraph/vta"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

// program is the module's code in SSA form (static single assignment:
// every variable set once, so a value can be followed back to where it
// was made), with a call graph and an index of every store, so a walk
// can go from a read to the writes behind it.
type program struct {
	module string
	// modules are the other modules whose code counts as the module's own.
	modules []string
	// skip lists the packages that are not part of the running program,
	// such as test helpers, or code that only reads what it sent.
	skip  []string
	funcs []*ssa.Function
	calls *callgraph.Graph
	// fieldStores holds the values stored into each struct field,
	// globalStores those stored into each package variable, mapUpdates
	// those put into each map (by where the map lives), and closures the
	// closures made of each function literal.
	fieldStores  map[*types.Var][]ssa.Value
	globalStores map[*ssa.Global][]ssa.Value
	mapUpdates   map[any][]ssa.Value
	closures     map[*ssa.Function][]*ssa.MakeClosure
}

var errLoad = errors.New("the code does not load")

// load reads every package of the Go module in dir and of the other
// modules named, outside tests, and builds their SSA form. Code of any
// further module is read from its types only: the walk stops at its edge.
func load(dir string, modules, skip []string) (*program, error) {
	// The code is read as built for Linux on amd64 whatever machine runs
	// this, so the files a build tag picks, and so the output, are the
	// same everywhere, as on CI.
	cfg := &packages.Config{
		Mode: packages.LoadSyntax | packages.NeedModule, Dir: dir,
		Env: append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0"),
	}
	patterns := []string{"./..."}
	for _, m := range modules {
		patterns = append(patterns, m+"/...")
	}
	pkgs, err := packages.Load(cfg, patterns...)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLoad, err)
	}
	var broken []string
	packages.Visit(pkgs, nil, func(p *packages.Package) {
		for _, e := range p.Errors {
			broken = append(broken, e.Error())
		}
	})
	if len(broken) > 0 || len(pkgs) == 0 || pkgs[0].Module == nil {
		return nil, fmt.Errorf("%w: %s", errLoad, strings.Join(broken, "; "))
	}
	ssaProg, _ := ssautil.Packages(pkgs, ssa.InstantiateGenerics)
	ssaProg.Build()
	all := ssautil.AllFunctions(ssaProg)
	p := &program{
		module:       tracedModule(pkgs, modules),
		modules:      modules,
		skip:         skip,
		fieldStores:  map[*types.Var][]ssa.Value{},
		globalStores: map[*ssa.Global][]ssa.Value{},
		mapUpdates:   map[any][]ssa.Value{},
		closures:     map[*ssa.Function][]*ssa.MakeClosure{},
	}
	p.calls = vta.CallGraph(all, nil)
	p.calls.DeleteSyntheticNodes()
	for fn := range all {
		if p.own(fn) {
			p.funcs = append(p.funcs, fn)
		}
	}
	sortFuncs(p.funcs)
	for _, fn := range p.funcs {
		p.index(fn)
	}
	return p, nil
}

// tracedModule is the path of the module in the folder the load ran in:
// the one that is not among the other modules.
func tracedModule(pkgs []*packages.Package, modules []string) string {
	for _, p := range pkgs {
		if !slices.Contains(modules, p.Module.Path) {
			return p.Module.Path
		}
	}
	return ""
}

func (p *program) index(fn *ssa.Function) {
	for _, b := range fn.Blocks {
		for _, in := range b.Instrs {
			switch in := in.(type) {
			case *ssa.Store:
				switch addr := in.Addr.(type) {
				case *ssa.FieldAddr:
					f := fieldOf(addr.X.Type(), addr.Field)
					p.fieldStores[f] = append(p.fieldStores[f], in.Val)
				case *ssa.Global:
					p.globalStores[addr] = append(p.globalStores[addr], in.Val)
				}
			case *ssa.MapUpdate:
				m := mapHome(in.Map)
				p.mapUpdates[m] = append(p.mapUpdates[m], in.Value)
			case *ssa.MakeClosure:
				if f, ok := in.Fn.(*ssa.Function); ok {
					p.closures[f] = append(p.closures[f], in)
				}
			}
		}
	}
}

// own says whether a function is the module's own code, with a body.
func (p *program) own(fn *ssa.Function) bool {
	if fn == nil || len(fn.Blocks) == 0 {
		return false
	}
	pkg := fn.Pkg
	if pkg == nil && fn.Origin() != nil {
		pkg = fn.Origin().Pkg
	}
	return pkg != nil && p.ownPath(pkg.Pkg.Path()) && !hasPrefix(pkg.Pkg.Path(), p.skip)
}

func (p *program) ownPath(path string) bool {
	within := func(module string) bool { return path == module || strings.HasPrefix(path, module+"/") }
	return within(p.module) || slices.ContainsFunc(p.modules, within)
}

// place names the package a function sits in, from the module's root,
// such as internal/record, or by its whole path when it is in another
// module.
func (p *program) place(fn *ssa.Function) string {
	pkg := fn.Pkg
	if pkg == nil && fn.Origin() != nil {
		pkg = fn.Origin().Pkg
	}
	if pkg == nil {
		return fn.String()
	}
	path := pkg.Pkg.Path()
	if folder, inside := strings.CutPrefix(path, p.module+"/"); inside {
		return folder
	}
	return path
}

// callers lists the call sites of a function in the module's own code.
func (p *program) callers(fn *ssa.Function) []ssa.CallInstruction {
	node := p.calls.Nodes[fn]
	if node == nil {
		return nil
	}
	var sites []ssa.CallInstruction
	for _, e := range node.In {
		if p.own(e.Caller.Func) {
			sites = append(sites, e.Site)
		}
	}
	return sites
}

// callees lists the functions a call may reach.
func (p *program) callees(site ssa.CallInstruction) []*ssa.Function {
	if f := site.Common().StaticCallee(); f != nil {
		return []*ssa.Function{f}
	}
	node := p.calls.Nodes[site.Parent()]
	if node == nil {
		return nil
	}
	var fns []*ssa.Function
	for _, e := range node.Out {
		if e.Site == site {
			fns = append(fns, e.Callee.Func)
		}
	}
	return fns
}

// fieldOf is the field a struct field access names. The type may be
// the struct, a pointer to it, or a named type of either.
func fieldOf(t types.Type, i int) *types.Var {
	return structOf(t).Field(i)
}

func structOf(t types.Type) *types.Struct {
	if ptr, ok := t.Underlying().(*types.Pointer); ok {
		t = ptr.Elem()
	}
	s, _ := t.Underlying().(*types.Struct)
	return s
}

// typeName is a struct's full name, such as net/http.Request, through
// one pointer.
func typeName(t types.Type) string {
	if ptr, ok := t.Underlying().(*types.Pointer); ok {
		t = ptr.Elem()
	}
	return types.TypeString(t, nil)
}

// mapHome is where a map lives: the struct field or package variable it
// is read from, or the map value itself.
func mapHome(m ssa.Value) any {
	switch m := m.(type) {
	case *ssa.UnOp:
		switch addr := m.X.(type) {
		case *ssa.FieldAddr:
			return fieldOf(addr.X.Type(), addr.Field)
		case *ssa.Global:
			return addr
		}
	case *ssa.Field:
		return fieldOf(m.X.Type(), m.Field)
	}
	return m
}
