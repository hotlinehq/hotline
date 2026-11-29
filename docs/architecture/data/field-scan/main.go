// Command field-scan lists every field the proxy sets on a record or a span:
// each call to attribute.String, Int, Bool, Float, Slice or Map with a fixed
// name, and each OpenTelemetry semantic convention (semconv) it uses. It
// prints one line per place: the name, the file and line, and the function.
// Names built at run time show the variable in angle brackets, such as
// <name>. Tests, verify.go's readers and the fuzz log are left out.
//
//	GOWORK=off go run . ../../../../src/hotline-proxy
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	root := os.Args[1]
	fs := token.NewFileSet()
	filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.Contains(p, "spectest") || strings.Contains(p, "fuzzlog") {
			return nil
		}
		f, err := parser.ParseFile(fs, p, nil, 0)
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			name := fn.Name.Name
			if fn.Recv != nil && len(fn.Recv.List) > 0 {
				t := fn.Recv.List[0].Type
				if s, ok := t.(*ast.StarExpr); ok {
					t = s.X
				}
				if id, ok := t.(*ast.Ident); ok {
					name = id.Name + "." + name
				}
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := c.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				key := ""
				if sk, ok := sel.X.(*ast.SelectorExpr); ok && strings.HasSuffix(sk.Sel.Name, "Key") {
					if xi, ok := sk.X.(*ast.Ident); ok && xi.Name == "semconv" {
						fmt.Printf("%s\t%s:%d\t%s\n", "semconv."+sk.Sel.Name, rel, fs.Position(c.Pos()).Line, name)
					}
					return true
				}
				x, ok := sel.X.(*ast.Ident)
				if !ok {
					return true
				}
				switch {
				case x.Name == "attribute" && len(c.Args) > 0:
					if strings.HasPrefix(sel.Sel.Name, "String") || strings.HasPrefix(sel.Sel.Name, "Int") || strings.HasPrefix(sel.Sel.Name, "Bool") || strings.HasPrefix(sel.Sel.Name, "Float") || sel.Sel.Name == "Slice" || sel.Sel.Name == "Map" {
						key = exprText(c.Args[0])
					}
				case x.Name == "semconv":
					key = "semconv." + sel.Sel.Name
				}
				if key != "" {
					fmt.Printf("%s\t%s:%d\t%s\n", key, rel, fs.Position(c.Pos()).Line, name)
				}
				return true
			})
		}
		return nil
	})
}

func exprText(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.BasicLit:
		return strings.Trim(v.Value, "\"")
	case *ast.BinaryExpr:
		return exprText(v.X) + exprText(v.Y)
	case *ast.Ident:
		return "<" + v.Name + ">"
	case *ast.SelectorExpr:
		return "<" + exprText(v.X) + "." + v.Sel.Name + ">"
	case *ast.CallExpr:
		return "<call>"
	}
	return "<?>"
}
