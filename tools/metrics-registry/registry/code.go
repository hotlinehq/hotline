// Package registry writes the metrics the proxy sends as an OpenTelemetry
// registry: a YAML file in OpenTelemetry Weaver's definition/2 format that
// lists each metric with its kind, unit, description and attributes
// (Peter, 2026-12-20). The names, kinds, units and descriptions are read
// from the proxy's Go code; the attributes come from what the proxy's
// tests received. Spike and decisions: metrics-docs/spike.md in the
// project files.
package registry

import (
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"sort"

	"golang.org/x/tools/go/packages"
)

// The packages whose calls and types make a metric.
const (
	meterPackage = "go.opentelemetry.io/otel/metric"
	otlpPackage  = "go.opentelemetry.io/proto/slim/otlp/metrics/v1"
)

// Kinds of metric, as the registry names its instruments.
const (
	Counter       = "counter"
	UpDownCounter = "updowncounter"
	Gauge         = "gauge"
	Histogram     = "histogram"
)

var (
	errLoad   = errors.New("could not read the code")
	errNoName = errors.New("a metric's name is not a constant")
)

// Made is a metric as the code makes it.
type Made struct {
	Name, Kind, Unit, Description string
	// File is the file that makes it, from the module's folder.
	File string
}

// instrumentKind is the kind of instrument a meter's method makes, and
// whether the method makes one at all.
func instrumentKind(method string) (string, bool) {
	switch method {
	case "Int64Counter", "Float64Counter", "Int64ObservableCounter", "Float64ObservableCounter":
		return Counter, true
	case "Int64UpDownCounter", "Float64UpDownCounter", "Int64ObservableUpDownCounter", "Float64ObservableUpDownCounter":
		return UpDownCounter, true
	case "Int64Histogram", "Float64Histogram":
		return Histogram, true
	case "Int64Gauge", "Float64Gauge", "Int64ObservableGauge", "Float64ObservableGauge":
		return Gauge, true
	}
	return "", false
}

// ReadCode finds every metric the Go module in dir makes, in two ways:
// an instrument made with OpenTelemetry's metric API, such as
// meter.Int64Counter("name", metric.WithUnit("s")), and a metric the code
// writes as an OTLP message itself, such as &metrics.Metric{Name: ...}.
// Test files are not read.
func ReadCode(dir string) ([]Made, error) {
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo,
		Dir:  dir,
		Env:  append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0"),
	}
	pkgs, err := packages.Load(cfg, "./...")
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLoad, err)
	}
	var made []Made
	for _, p := range pkgs {
		if len(p.Errors) > 0 {
			return nil, fmt.Errorf("%w: %s: %w", errLoad, p.PkgPath, p.Errors[0])
		}
		for _, f := range p.Syntax {
			found, err := metricsIn(p, f, dir)
			if err != nil {
				return nil, err
			}
			made = append(made, found...)
		}
	}
	sort.Slice(made, func(i, j int) bool { return made[i].Name < made[j].Name })
	return made, nil
}

// metricsIn are the metrics one file makes.
func metricsIn(p *packages.Package, f *ast.File, dir string) ([]Made, error) {
	var made []Made
	var err error
	ast.Inspect(f, func(n ast.Node) bool {
		if err != nil {
			return false
		}
		var m Made
		found := false
		switch n := n.(type) {
		case *ast.CallExpr:
			m, found, err = instrument(p, n)
		case *ast.CompositeLit:
			m, found, err = otlpMetric(p, f, n)
		}
		if found {
			m.File = fileOf(p.Fset.Position(n.Pos()), dir)
			made = append(made, m)
		}
		return true
	})
	return made, err
}

// instrument is the metric a call to one of the meter's instrument
// methods makes, and whether the call is one.
func instrument(p *packages.Package, call *ast.CallExpr) (Made, bool, error) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return Made{}, false, nil
	}
	kind, known := instrumentKind(sel.Sel.Name)
	if !known || !isNamed(p.TypesInfo.TypeOf(sel.X), meterPackage, "Meter") {
		return Made{}, false, nil
	}
	name, isConstant := text(p, call.Args[0])
	if !isConstant {
		return Made{}, false, fmt.Errorf("%w: %s", errNoName, p.Fset.Position(call.Pos()))
	}
	m := Made{Name: name, Kind: kind}
	for _, option := range call.Args[1:] {
		oc, ok := option.(*ast.CallExpr)
		if !ok {
			continue
		}
		switch funcPath(p, oc) {
		case meterPackage + ".WithUnit":
			m.Unit, _ = text(p, oc.Args[0])
		case meterPackage + ".WithDescription":
			m.Description, _ = text(p, oc.Args[0])
		}
	}
	return m, true, nil
}

// otlpMetric is the metric an OTLP Metric literal makes, and whether the
// literal is one.
func otlpMetric(p *packages.Package, f *ast.File, lit *ast.CompositeLit) (Made, bool, error) {
	if !isNamed(p.TypesInfo.TypeOf(lit), otlpPackage, "Metric") {
		return Made{}, false, nil
	}
	m := Made{}
	for _, e := range lit.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, _ := kv.Key.(*ast.Ident)
		switch key.Name {
		case "Name":
			name, isConstant := text(p, kv.Value)
			if !isConstant {
				return Made{}, false, fmt.Errorf("%w: %s", errNoName, p.Fset.Position(kv.Pos()))
			}
			m.Name = name
		case "Unit":
			m.Unit, _ = text(p, kv.Value)
		case "Description":
			m.Description, _ = text(p, kv.Value)
		case "Data":
			m.Kind = otlpKind(p, f, kv.Value)
		}
	}
	return m, true, nil
}

// otlpKind is the kind of an OTLP metric's Data: a sum is a counter when
// it only grows (IsMonotonic) and an up and down counter otherwise.
func otlpKind(p *packages.Package, f *ast.File, data ast.Expr) string {
	t := p.TypesInfo.TypeOf(data)
	switch {
	case isNamed(t, otlpPackage, "Metric_Gauge"):
		return Gauge
	case isNamed(t, otlpPackage, "Metric_Histogram"), isNamed(t, otlpPackage, "Metric_ExponentialHistogram"):
		return Histogram
	}
	sum := sumLiteral(p, f, data)
	if sum != nil && growsOnly(p, sum) {
		return Counter
	}
	return UpDownCounter
}

// sumLiteral is the Sum literal a Metric_Sum holds, written in place or in
// the variable it names, or nil when it is neither.
func sumLiteral(p *packages.Package, f *ast.File, data ast.Expr) *ast.CompositeLit {
	wrapper, ok := ast.Unparen(unaddress(data)).(*ast.CompositeLit)
	if !ok {
		return nil
	}
	for _, e := range wrapper.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		switch v := unaddress(kv.Value).(type) {
		case *ast.CompositeLit:
			return v
		case *ast.Ident:
			return definedAs(p, f, p.TypesInfo.ObjectOf(v))
		}
	}
	return nil
}

// definedAs is the literal a variable is defined with in file f.
func definedAs(p *packages.Package, f *ast.File, v types.Object) *ast.CompositeLit {
	var lit *ast.CompositeLit
	ast.Inspect(f, func(n ast.Node) bool {
		a, ok := n.(*ast.AssignStmt)
		if !ok || a.Tok != token.DEFINE || len(a.Lhs) != len(a.Rhs) {
			return lit == nil
		}
		for i, l := range a.Lhs {
			if id, ok := l.(*ast.Ident); ok && p.TypesInfo.Defs[id] == v {
				lit, _ = unaddress(a.Rhs[i]).(*ast.CompositeLit)
			}
		}
		return lit == nil
	})
	return lit
}

// growsOnly says whether a Sum literal sets IsMonotonic to true.
func growsOnly(p *packages.Package, sum *ast.CompositeLit) bool {
	for _, e := range sum.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, _ := kv.Key.(*ast.Ident); key.Name == "IsMonotonic" {
			tv := p.TypesInfo.Types[kv.Value]
			return tv.Value != nil && constant.BoolVal(tv.Value)
		}
	}
	return false
}

func unaddress(e ast.Expr) ast.Expr {
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.AND {
		return u.X
	}
	return e
}

// text is the constant text e stands for, and whether it is one.
func text(p *packages.Package, e ast.Expr) (string, bool) {
	tv := p.TypesInfo.Types[e]
	if tv.Value == nil || tv.Value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(tv.Value), true
}

// funcPath is the package path and name of the function a call calls.
func funcPath(p *packages.Package, call *ast.CallExpr) string {
	var id *ast.Ident
	switch f := call.Fun.(type) {
	case *ast.Ident:
		id = f
	case *ast.SelectorExpr:
		id = f.Sel
	default:
		return ""
	}
	obj := p.TypesInfo.ObjectOf(id)
	if obj == nil || obj.Pkg() == nil {
		return ""
	}
	return obj.Pkg().Path() + "." + obj.Name()
}

// isNamed says whether t, or what it points to, is the named type pkg.name.
func isNamed(t types.Type, pkg, name string) bool {
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == pkg && n.Obj().Name() == name
}

// fileOf is the file of a position, as a path from dir. The line is left
// out, so the registry changes only when a metric moves to another file.
func fileOf(pos token.Position, dir string) string {
	abs, _ := filepath.Abs(dir)
	rel, err := filepath.Rel(abs, pos.Filename)
	if err != nil {
		rel = pos.Filename
	}
	return filepath.ToSlash(rel)
}
