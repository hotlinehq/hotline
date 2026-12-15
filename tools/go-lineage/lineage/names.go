package lineage

import (
	"go/constant"
	"go/token"
	"go/types"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// constantPrefix starts the name of every constant: a value written in
// the code, the same on every call. The value follows it (Peter,
// 2026-12-15), as in constant "passthrough".
const constantPrefix = "constant "

// anyPart stands for the part of a field name the code works out while it
// runs, such as a header's name.
const anyPart = "*"

// sourceName names a value a walk could not see past, in the code's own
// words: the function called (time.Now), the field read
// (net/http.Request.Host), the package variable, or the type a handler is
// given (net/http.Request).
func sourceName(p *program, v ssa.Value) string {
	switch v := v.(type) {
	case *ssa.Const:
		return constantName(v)
	case *ssa.Global:
		return v.Pkg.Pkg.Path() + "." + v.Name()
	case *ssa.Call:
		return calleeName(v.Common())
	case *ssa.Field:
		return fieldName(v.X.Type(), v.Field)
	case *ssa.FieldAddr:
		return fieldName(v.X.Type(), v.Field)
	case *ssa.UnOp:
		if fa, ok := v.X.(*ssa.FieldAddr); ok {
			return fieldName(fa.X.Type(), fa.Field)
		}
	case *ssa.Parameter:
		return inputName(p, v.Type(), v.Parent(), v.Name())
	case *ssa.FreeVar:
		return inputName(p, v.Type(), v.Parent(), v.Name())
	}
	return clean(v.String()) + " in " + p.place(v.Parent())
}

// fieldName names a struct field as its type and name. A field of a
// struct type with no name is named by its package.
func fieldName(t types.Type, i int) string {
	f := fieldOf(t, i)
	name := typeName(t)
	if strings.HasPrefix(name, "struct{") && f.Pkg() != nil {
		name = f.Pkg().Path()
	}
	return name + "." + f.Name()
}

// inputName names a value handed in from outside the module's code: by
// its type when another module defines it, else by the function and the
// parameter.
func inputName(p *program, t types.Type, fn *ssa.Function, param string) string {
	name := typeName(t)
	if named, ok := derefNamed(t); ok && named.Obj().Pkg() != nil && !p.ownPath(named.Obj().Pkg().Path()) {
		return name
	}
	return clean(fn.String()) + " " + param
}

func derefNamed(t types.Type) (*types.Named, bool) {
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	n, ok := t.(*types.Named)
	return n, ok
}

// calleeName names the function a call reaches, such as time.Now,
// net/http.Header.Get or net.Conn.RemoteAddr.
func calleeName(c *ssa.CallCommon) string {
	if c.IsInvoke() {
		return clean(c.Method.FullName())
	}
	if fn := c.StaticCallee(); fn != nil {
		if fn.Origin() != nil {
			fn = fn.Origin()
		}
		return clean(fn.String())
	}
	return "a function value"
}

// clean drops the brackets, stars and type arguments Go puts into a
// method's name: (*net/http.Request).Context is net/http.Request.Context.
func clean(name string) string {
	if i := strings.Index(name, "["); i >= 0 {
		if j := strings.LastIndex(name, "]"); j > i {
			name = name[:i] + name[j+1:]
		}
	}
	return strings.NewReplacer("(", "", ")", "", "*", "").Replace(name)
}

// keyName is a field's name as the code writes it, with * for a part
// worked out while the program runs.
func keyName(v ssa.Value) string {
	switch v := v.(type) {
	case *ssa.Const:
		if v.Value != nil && v.Value.Kind() == constant.String {
			return constant.StringVal(v.Value)
		}
	case *ssa.Convert:
		return keyName(v.X)
	case *ssa.ChangeType:
		return keyName(v.X)
	case *ssa.BinOp:
		return joinStars(keyName(v.X) + keyName(v.Y))
	}
	return anyPart
}

func joinStars(s string) string {
	for strings.Contains(s, anyPart+anyPart) {
		s = strings.ReplaceAll(s, anyPart+anyPart, anyPart)
	}
	return s
}

// constText writes a constant as an example, as the examples file does: a
// string in quotes, a number or a truth value in Go's words. A zero value
// gives nothing.
func constText(c *ssa.Const) string {
	if c.Value == nil {
		return ""
	}
	if name := namedConst(c); name != "" {
		return name
	}
	if c.Value.Kind() == constant.String {
		return strconv.Quote(constant.StringVal(c.Value))
	}
	return c.Value.ExactString()
}

// namedConst is the name its package gives a constant of a named type,
// such as log.SeverityInfo for the 9 of a log.Severity, or "" when the
// package names none. The first name in the package's order wins.
func namedConst(c *ssa.Const) string {
	named, ok := c.Type().(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return ""
	}
	pkg := named.Obj().Pkg()
	for _, name := range pkg.Scope().Names() {
		k, ok := pkg.Scope().Lookup(name).(*types.Const)
		if ok && types.Identical(k.Type(), named) && constant.Compare(k.Val(), token.EQL, c.Value) {
			return pkg.Name() + "." + name
		}
	}
	return ""
}

// constantName names a constant by its value. A zero value with no text of
// its own, such as a nil pointer or an empty struct, is named as such.
func constantName(c *ssa.Const) string {
	if text := constText(c); text != "" {
		return constantPrefix + text
	}
	return constantPrefix + "zero " + goType(c.Type())
}

// goType writes a value's type as Go code names it in its own package:
// string, int64, []string, time.Time.
func goType(t types.Type) string {
	return types.TypeString(t, func(p *types.Package) string { return p.Name() })
}
