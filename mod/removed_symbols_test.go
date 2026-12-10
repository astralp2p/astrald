package mod_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The syntax a removed symbol is found by.
const (
	byName     = "identifier"
	bySelector = "selector"
	byImport   = "import"
	byOp       = "op name"
)

// symbol is a removed symbol: the syntax it is found by and its text.
type symbol struct{ kind, text string }

// legacySymbols are the pushes, pulls and syncs of contracts and expulsions
// that SwarmState sync replaced. The list is the Done of
// https://wiki.satforge.dev/doc/mM6XUJeN91.
var legacySymbols = []symbol{
	{byName, "PushToLocalSwarm"},
	{byName, "PushToSiblingsRetry"},
	{byName, "pushContractToSiblings"},
	{byName, "SyncNodesTask"},
	{byName, "syncSiblings"},
	{byName, "syncExpulsions"},
	{byName, "syncAppContracts"},
	{byName, "pushRelayContract"},
	{byName, "runPeriodicSiblingSync"},
	{byName, "runReconcile"},
	{byName, "FetchRelayContracts"},
	{byName, "pullRelays"},
	// note: AddStructPrefix(mod, "Op") registers these methods as the ops
	// below.
	{byName, "OpRelayDigest"},
	{byName, "OpRelayContracts"},
	{byOp, "user.relay_digest"},
	{byOp, "user.relay_contracts"},
}

// policySymbols are the blocking policy asks that SwarmState requests
// replaced, and the packages they came from. The list is item 6 of the Done of
// https://wiki.satforge.dev/doc/v1loHE0yN9.
var policySymbols = []symbol{
	{bySelector, "policy.Ask"},
	{byImport, "github.com/astralp2p/astral-go/api/policy"},
	{byImport, "github.com/astralp2p/astrald/lib/policyconf"},
}

// TestRemovedSymbolsAbsent fails when a symbol of legacySymbols or
// policySymbols returns anywhere in the module.
//
// note: two paths of the legacy ticket stay by design and are on no list (S5,
// default B). An Expulsion is pushed to its subject alone (pushOwnExpulsion),
// and its subject accepts only its own (receiveExpulsion). user.contract
// (OpContract) still serves the node's active contract to a directly linked
// peer, as a read for external clients. Option A of S5 would add the push of
// the node's own membership, and needs the legacy Done amended first.
func TestRemovedSymbolsAbsent(t *testing.T) {
	// why the skip: the lists of this file name every removed op.
	hits, files, err := findRemovedSymbols("..", filepath.Join("..", "mod", "removed_symbols_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	// why: a scan that reads nothing passes vacuously.
	if files == 0 {
		t.Fatal("no Go files found under the module root")
	}
	for _, h := range hits {
		t.Errorf("%v: the removed %v %v is back", h.pos, h.kind, h.text)
	}
}

// TestFindRemovedSymbolsReportsEachKind runs the scan over a fixture holding
// one removed symbol of each kind, near misses, and copies in the places the
// scan skips.
func TestFindRemovedSymbolsReportsEachKind(t *testing.T) {
	root := t.TempDir()
	removed := "package a\n\nimport \"github.com/astralp2p/astral-go/api/policy\"\n\nfunc SyncNodesTask() {}\n\n" +
		"func f() {\n\tpolicy.Ask(nil)\n\t_ = \"user.relay_digest?issuer=x\"\n}\n"
	nearMisses := "package a\n\nimport \"github.com/astralp2p/astral-go/api/policyx\"\n\n" +
		"func g() {\n\tPushToSiblings()\n\tpolicies.Ask()\n\t_ = \"user.relay_digests\"\n}\n"
	write(t, filepath.Join(root, "a", "removed.go"), removed)
	write(t, filepath.Join(root, "a", "near_misses.go"), nearMisses)
	write(t, filepath.Join(root, "a", "skipped.go"), removed)
	write(t, filepath.Join(root, "a", "testdata", "removed.go"), removed)
	write(t, filepath.Join(root, ".hidden", "removed.go"), removed)

	hits, files, err := findRemovedSymbols(root, filepath.Join(root, "a", "skipped.go"))
	if err != nil {
		t.Fatal(err)
	}
	if files != 2 {
		t.Errorf("parsed %d files, want 2", files)
	}
	var got []string
	for _, h := range hits {
		got = append(got, fmt.Sprintf("%s:%d %s %s", filepath.Base(h.pos.Filename), h.pos.Line, h.kind, h.text))
	}
	want := []string{
		"removed.go:3 import github.com/astralp2p/astral-go/api/policy",
		"removed.go:5 identifier SyncNodesTask",
		"removed.go:8 selector policy.Ask",
		"removed.go:9 op name user.relay_digest",
	}
	if !slices.Equal(got, want) {
		t.Errorf("hits = %q, want %q", got, want)
	}
}

// hit is a removed symbol found at pos.
type hit struct {
	pos token.Position
	symbol
}

// findRemovedSymbols parses every Go file under root but skip, and returns
// each removed symbol it finds, in file order, and the number of files parsed.
// It skips testdata, vendor and hidden directories.
//
// note: the scan reads syntax, not types. policy.Ask is found by the name the
// package is imported as, and an op name by a string literal that holds the
// op, alone or before a query.
func findRemovedSymbols(root, skip string) (hits []hit, files int, err error) {
	removed := map[symbol]bool{}
	for _, s := range slices.Concat(legacySymbols, policySymbols) {
		removed[s] = true
	}
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && path != root && skipsDir(d.Name()):
			return filepath.SkipDir
		case d.IsDir() || !strings.HasSuffix(path, ".go") || path == skip:
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		files++
		ast.Inspect(f, func(n ast.Node) bool {
			if s, ok := symbolOf(n); ok && removed[s] {
				hits = append(hits, hit{fset.Position(n.Pos()), s})
			}
			return true
		})
		return nil
	})
	return hits, files, err
}

// skipsDir reports whether the scan skips the directory name.
func skipsDir(name string) bool {
	return name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".")
}

// symbolOf returns n as a symbol of the kind n's syntax is found by.
func symbolOf(n ast.Node) (symbol, bool) {
	switch n := n.(type) {
	case *ast.Ident:
		return symbol{byName, n.Name}, true
	case *ast.SelectorExpr:
		if x, ok := n.X.(*ast.Ident); ok {
			return symbol{bySelector, x.Name + "." + n.Sel.Name}, true
		}
	case *ast.ImportSpec:
		path, err := strconv.Unquote(n.Path.Value)
		return symbol{byImport, path}, err == nil
	case *ast.BasicLit:
		s, err := strconv.Unquote(n.Value)
		op, _, _ := strings.Cut(s, "?")
		return symbol{byOp, op}, n.Kind == token.STRING && err == nil
	}
	return symbol{}, false
}

// write creates the file path with the text, and its directories.
func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}
