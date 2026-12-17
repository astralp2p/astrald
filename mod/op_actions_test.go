package mod_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/astral/log"
)

// TestEveryOpAsksWhatItsRowSays fails when the types an op asks Authorize for differ from its row in opActions.
func TestEveryOpAsksWhatItsRowSays(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("*", "src"))
	if err != nil {
		t.Fatal(err)
	}
	s := &scanner{ops: map[string]*fnode{}, fields: map[string][]field{}}
	for _, dir := range dirs {
		if err := s.parse(dir); err != nil {
			t.Fatal(err)
		}
	}
	for _, op := range slices.Sorted(maps.Keys(s.ops)) {
		asks := s.asks(s.ops[op])
		row, ok := opActions[op]
		if !ok {
			t.Errorf("%s: has no row; it asks %q", op, asks)
			continue
		}
		want := row
		if len(row) == 1 && strings.HasPrefix(row[0], "why: ") {
			want = nil
		}
		if !slices.Equal(asks, want) {
			t.Errorf("%s: asks %q, its row says %q", op, asks, row)
		}
	}
	for _, op := range slices.Sorted(maps.Keys(opActions)) {
		if _, ok := s.ops[op]; !ok {
			t.Errorf("%s: row names no op", op)
		}
	}
}

type scanner struct {
	ops    map[string]*fnode
	fields map[string][]field
}

type srcPackage struct {
	funcs map[string][]*fnode
}

// fnode is a function body; decl is nil for a function literal.
type fnode struct {
	decl    *ast.FuncDecl
	typ     *ast.FuncType
	body    *ast.BlockStmt
	imports map[string]string
	p       *srcPackage
}

type field struct {
	value   ast.Expr
	imports map[string]string
	p       *srcPackage
}

type site struct {
	caller *fnode
	call   *ast.CallExpr
}

// lit is a composite literal with its type named <import path base>.<type>, or "" for a type of its own package.
type lit struct {
	c    *ast.CompositeLit
	name string
}

type opScan struct {
	*scanner
	sites map[*fnode][]site
	memo  map[ast.Expr][]lit
}

func (s *scanner) parse(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	p := &srcPackage{funcs: map[string][]*fnode{}}
	// note: each module directory is named after its ModuleName, the scope its ops are called under.
	module := filepath.Base(filepath.Dir(dir))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, e.Name()), nil, 0)
		if err != nil {
			return err
		}
		imports := map[string]string{}
		for _, imp := range file.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			name := pathpkg.Base(path)
			if imp.Name != nil {
				name = imp.Name.Name
			}
			imports[name] = pathpkg.Base(path)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				if n.Body == nil {
					return false
				}
				f := &fnode{decl: n, typ: n.Type, body: n.Body, imports: imports, p: p}
				p.funcs[n.Name.Name] = append(p.funcs[n.Name.Name], f)
				name, ok := strings.CutPrefix(n.Name.Name, "Op")
				if ok && ast.IsExported(name) && n.Recv != nil && types.ExprString(n.Recv.List[0].Type) == "*Module" {
					s.ops[module+"."+log.ToSnakeCase(name)] = f
				}
			case *ast.KeyValueExpr:
				if k, ok := n.Key.(*ast.Ident); ok {
					s.fields[k.Name] = append(s.fields[k.Name], field{n.Value, imports, p})
				}
			}
			return true
		})
	}
	return nil
}

// asks returns the sorted types of the composite literals that reach an Authorize call in op or in a function it runs.
func (s *scanner) asks(op *fnode) []string {
	o := &opScan{scanner: s, sites: map[*fnode][]site{}, memo: map[ast.Expr][]lit{}}
	reached := []*fnode{op}
	seen := map[*fnode]bool{op: true}
	for i := 0; i < len(reached); i++ {
		f := reached[i]
		ast.Inspect(f.body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				for _, c := range f.p.callees(f, call) {
					o.sites[c] = append(o.sites[c], site{f, call})
					if !seen[c] {
						seen[c] = true
						reached = append(reached, c)
					}
				}
			}
			return true
		})
	}
	var out []string
	for _, f := range reached {
		ast.Inspect(f.body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && callName(call) == "Authorize" {
				for _, arg := range call.Args {
					for _, l := range o.lits(f, arg) {
						if l.name != "" {
							out = append(out, l.name)
						}
					}
				}
			}
			return true
		})
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// lits returns the composite literals e can evaluate to in f.
func (o *opScan) lits(f *fnode, e ast.Expr) []lit {
	if out, ok := o.memo[e]; ok {
		return out
	}
	o.memo[e] = nil
	var out []lit
	switch e := ast.Unparen(e).(type) {
	case *ast.UnaryExpr:
		out = o.lits(f, e.X)
	case *ast.CompositeLit:
		l := lit{c: e}
		if t, ok := e.Type.(*ast.SelectorExpr); ok {
			if x, ok := t.X.(*ast.Ident); ok && f.imports[x.Name] != "" {
				l.name = f.imports[x.Name] + "." + t.Sel.Name
			}
		}
		out = []lit{l}
	case *ast.Ident:
		for _, s := range o.sites[f] {
			for _, arg := range bound(f, e.Name, s.call) {
				out = append(out, o.lits(s.caller, arg)...)
			}
		}
		ast.Inspect(f.body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				for i, lhs := range n.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name == e.Name && len(n.Rhs) == len(n.Lhs) {
						out = append(out, o.lits(f, n.Rhs[i])...)
					}
				}
			case *ast.ValueSpec:
				for i, id := range n.Names {
					if id.Name == e.Name && i < len(n.Values) {
						out = append(out, o.lits(f, n.Values[i])...)
					}
				}
			}
			return true
		})
	case *ast.CallExpr:
		out = o.results(f, e)
	}
	o.memo[e] = out
	return out
}

// results returns the composite literals call can return. A method skips the branch of `if recv.F` that its
// receiver, set by a literal, rules out.
func (o *opScan) results(f *fnode, call *ast.CallExpr) []lit {
	sel, _ := call.Fun.(*ast.SelectorExpr)
	callees := f.p.callees(f, call)
	if len(callees) == 0 && sel != nil {
		callees = o.funcFields(f.p, sel.Sel.Name)
	}
	var out []lit
	for _, c := range callees {
		recvs := []lit{{}}
		if c.decl != nil && c.decl.Recv != nil && len(c.decl.Recv.List[0].Names) > 0 && sel != nil {
			if ls := o.lits(f, sel.X); len(ls) > 0 {
				recvs = ls
			}
		}
		for _, r := range recvs {
			truth := func(cond ast.Expr) (value, known bool) {
				s, ok := cond.(*ast.SelectorExpr)
				if !ok || r.c == nil || types.ExprString(s.X) != c.decl.Recv.List[0].Names[0].Name ||
					types.ExprString(r.c.Type) != strings.TrimPrefix(types.ExprString(c.decl.Recv.List[0].Type), "*") {
					return false, false
				}
				for _, el := range r.c.Elts {
					kv, ok := el.(*ast.KeyValueExpr)
					if !ok {
						return false, false
					}
					if k, _ := kv.Key.(*ast.Ident); k != nil && k.Name == s.Sel.Name {
						v := types.ExprString(kv.Value)
						return v == "true", v == "true" || v == "false"
					}
				}
				return false, true
			}
			for _, res := range returns(c.body.List, truth) {
				out = append(out, o.lits(c, res)...)
			}
		}
	}
	return out
}

// funcFields returns the functions a composite literal gives the field name: in any package for an exported name,
// in p for another.
func (s *scanner) funcFields(p *srcPackage, name string) []*fnode {
	var out []*fnode
	for _, fv := range s.fields[name] {
		if fv.p != p && !ast.IsExported(name) {
			continue
		}
		switch v := fv.value.(type) {
		case *ast.FuncLit:
			out = append(out, &fnode{typ: v.Type, body: v.Body, imports: fv.imports, p: fv.p})
		case *ast.Ident:
			for _, f := range fv.p.funcs[v.Name] {
				if f.decl.Recv == nil {
					out = append(out, f)
				}
			}
		case *ast.SelectorExpr:
			out = append(out, fv.p.funcs[v.Sel.Name]...)
			if v.Sel.Name != name {
				out = append(out, s.funcFields(fv.p, v.Sel.Name)...)
			}
		}
	}
	return out
}

// returns lists the results stmts can return, skipping the branch of an if whose condition truth knows.
func returns(stmts []ast.Stmt, truth func(ast.Expr) (value, known bool)) []ast.Expr {
	var out []ast.Expr
	for _, s := range stmts {
		switch s := s.(type) {
		case *ast.ReturnStmt:
			return append(out, s.Results...)
		case *ast.IfStmt:
			v, known := truth(s.Cond)
			if !known || v {
				out = append(out, returns(s.Body.List, truth)...)
				if n := len(s.Body.List); known && n > 0 {
					if _, ends := s.Body.List[n-1].(*ast.ReturnStmt); ends {
						return out
					}
				}
			}
			if s.Else != nil && (!known || !v) {
				out = append(out, returns([]ast.Stmt{s.Else}, truth)...)
			}
		default:
			ast.Inspect(s, func(n ast.Node) bool {
				if r, ok := n.(*ast.ReturnStmt); ok {
					out = append(out, r.Results...)
				}
				return true
			})
		}
	}
	return out
}

// bound returns the arguments call passes for the receiver or parameter name of f.
func bound(f *fnode, name string, call *ast.CallExpr) []ast.Expr {
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok && f.decl != nil && f.decl.Recv != nil {
		if names := f.decl.Recv.List[0].Names; len(names) > 0 && names[0].Name == name {
			return []ast.Expr{sel.X}
		}
	}
	i := 0
	for _, p := range f.typ.Params.List {
		for _, n := range p.Names {
			if n.Name == name && i < len(call.Args) {
				if _, variadic := p.Type.(*ast.Ellipsis); variadic {
					return call.Args[i:]
				}
				return call.Args[i : i+1]
			}
			i++
		}
	}
	return nil
}

// callees returns the functions of p that call can run.
//
// note: a call matches by name and argument count. x.F.M() with an exported field F, and x.M() with x set only by
// calls to functions p does not declare, run code of another package.
func (p *srcPackage) callees(f *fnode, call *ast.CallExpr) []*fnode {
	method := false
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
		switch x := sel.X.(type) {
		case *ast.SelectorExpr:
			if x.Sel.IsExported() {
				return nil
			}
		case *ast.Ident:
			external, local := false, false
			ast.Inspect(f.body, func(n ast.Node) bool {
				a, ok := n.(*ast.AssignStmt)
				if !ok || len(a.Rhs) != 1 || !slices.ContainsFunc(a.Lhs, func(l ast.Expr) bool { return types.ExprString(l) == x.Name }) {
					return true
				}
				if c, ok := a.Rhs[0].(*ast.CallExpr); ok && len(p.funcs[callName(c)]) == 0 {
					external = true
				} else {
					local = true
				}
				return true
			})
			if external && !local {
				return nil
			}
		}
		method = true
	}
	var out []*fnode
	for _, fn := range p.funcs[callName(call)] {
		params := fn.typ.Params.List
		n := fn.typ.Params.NumFields()
		variadic := false
		if len(params) > 0 {
			_, variadic = params[len(params)-1].Type.(*ast.Ellipsis)
		}
		if (fn.decl.Recv != nil) == method && (len(call.Args) == n || variadic && len(call.Args) >= n-1) {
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
