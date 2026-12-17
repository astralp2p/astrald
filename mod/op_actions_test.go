package mod_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/astral/log"
)

// TestEveryOpAsksWhatItsRowSays fails when the types an op asks Authorize for differ from its row in opActions.
func TestEveryOpAsksWhatItsRowSays(t *testing.T) {
	ops, err := scanOpActions(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range slices.Sorted(maps.Keys(ops)) {
		row, ok := opActions[op]
		if !ok {
			t.Errorf("%s: has no row; it asks %q", op, ops[op])
			continue
		}
		want := row
		if len(row) == 1 && strings.HasPrefix(row[0], "why: ") {
			want = nil
		}
		if !slices.Equal(ops[op], want) {
			t.Errorf("%s: asks %q, its row says %q", op, ops[op], row)
		}
	}
	for _, op := range slices.Sorted(maps.Keys(opActions)) {
		if _, ok := ops[op]; !ok {
			t.Errorf("%s: row names no op", op)
		}
	}
}

// scanOpActions returns, per op of every root/<module>/src package, the sorted types the op asks Authorize for.
//
// note: each module directory is named after its ModuleName, the scope its ops are called under.
func scanOpActions(root string) (map[string][]string, error) {
	dirs, err := filepath.Glob(filepath.Join(root, "*", "src"))
	if err != nil {
		return nil, err
	}
	ops := map[string][]string{}
	for _, dir := range dirs {
		module := filepath.Base(filepath.Dir(dir))
		p, err := parseSrc(dir)
		if err != nil {
			return nil, err
		}
		for _, fns := range p {
			for _, fn := range fns {
				if name, ok := opName(fn); ok {
					ops[module+"."+name] = p.asks(fn)
				}
			}
		}
	}
	return ops, nil
}

// srcPackage holds every function of one package, keyed by name.
//
// note: a call is matched to functions by name and argument count alone, as resolving receivers needs type checking.
type srcPackage map[string][]*ast.FuncDecl

func parseSrc(dir string) (srcPackage, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	p := srcPackage{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, e.Name()), nil, 0)
		if err != nil {
			return nil, err
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
				p[fn.Name.Name] = append(p[fn.Name.Name], fn)
			}
		}
	}
	return p, nil
}

// opName returns the name AddStructPrefix(mod, "Op") registers fn under, if fn is an Op method of *Module.
func opName(fn *ast.FuncDecl) (string, bool) {
	if fn.Recv == nil || types.ExprString(fn.Recv.List[0].Type) != "*Module" {
		return "", false
	}
	name, ok := strings.CutPrefix(fn.Name.Name, "Op")
	if !ok || !ast.IsExported(name) {
		return "", false
	}
	return log.ToSnakeCase(name), true
}

// asks returns the sorted types of the composite literals that reach an Authorize call in op or in a function of
// this package it calls.
func (p srcPackage) asks(op *ast.FuncDecl) []string {
	var out []string
	seen := map[*ast.FuncDecl]bool{}
	var walk func(fn *ast.FuncDecl)
	walk = func(fn *ast.FuncDecl) {
		if seen[fn] {
			return
		}
		seen[fn] = true
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if callName(call) == "Authorize" {
				for _, arg := range call.Args {
					out = append(out, p.literals(fn, arg, map[ast.Expr]bool{})...)
				}
			}
			for _, callee := range p.callees(call) {
				walk(callee)
			}
			return true
		})
	}
	walk(op)
	slices.Sort(out)
	return slices.Compact(out)
}

// literals returns the types of the composite literals e evaluates to in fn: e itself, a value assigned to the local
// variable e names, or a result of the function of this package e calls.
func (p srcPackage) literals(fn *ast.FuncDecl, e ast.Expr, seen map[ast.Expr]bool) []string {
	if seen[e] {
		return nil
	}
	seen[e] = true
	var out []string
	switch e := ast.Unparen(e).(type) {
	case *ast.UnaryExpr:
		return p.literals(fn, e.X, seen)
	case *ast.CompositeLit:
		return []string{types.ExprString(e.Type)}
	case *ast.Ident:
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				for i, lhs := range n.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name == e.Name && len(n.Rhs) == len(n.Lhs) {
						out = append(out, p.literals(fn, n.Rhs[i], seen)...)
					}
				}
			case *ast.ValueSpec:
				for i, id := range n.Names {
					if id.Name == e.Name && i < len(n.Values) {
						out = append(out, p.literals(fn, n.Values[i], seen)...)
					}
				}
			}
			return true
		})
	case *ast.CallExpr:
		for _, callee := range p.callees(e) {
			ast.Inspect(callee.Body, func(n ast.Node) bool {
				if r, ok := n.(*ast.ReturnStmt); ok {
					for _, res := range r.Results {
						out = append(out, p.literals(callee, res, seen)...)
					}
				}
				return true
			})
		}
	}
	return out
}

// callees returns the functions of this package that take as many arguments as call passes: a plain function for
// f(), a method of any type for x.M(), and none for x.F.M(), as an exported field F holds another module.
func (p srcPackage) callees(call *ast.CallExpr) []*ast.FuncDecl {
	method := false
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
		if x, ok := sel.X.(*ast.SelectorExpr); ok && x.Sel.IsExported() {
			return nil
		}
		method = true
	}
	var out []*ast.FuncDecl
	for _, fn := range p[callName(call)] {
		params := fn.Type.Params.List
		n := fn.Type.Params.NumFields()
		variadic := false
		if len(params) > 0 {
			_, variadic = params[len(params)-1].Type.(*ast.Ellipsis)
		}
		if (fn.Recv != nil) == method && (len(call.Args) == n || variadic && len(call.Args) >= n-1) {
			out = append(out, fn)
		}
	}
	return out
}

func callName(call *ast.CallExpr) string {
	switch f := call.Fun.(type) {
	case *ast.SelectorExpr:
		return f.Sel.Name
	case *ast.Ident:
		return f.Name
	}
	return ""
}
