package mod_test

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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

// removedOps are the claim, join and policy setter ops that the join through
// a carrier and SwarmState requests replaced, and the Go names that served,
// called or pushed for them.
//
// note: user.introduce returned as a SwarmState sync that pushes no contract
// (D125, operator 2026-12-10), so it is on no list; the contact and the pushes
// it once used stay below.
var removedOps = []symbol{
	{byOp, "user.accept_contract"},
	{byOp, "user.new_node_contract"},
	{byOp, "user.request_membership"},
	{byOp, "user.accept_membership"},
	{byOp, "apphost.set_app_register_policy"},
	{byOp, "user.set_swarm_join_policy"},
	{byOp, "user.set_swarm_invite_policy"},
	{byOp, "user.set_contract_accept_policy"},
	// note: AddStructPrefix(mod, "Op") registers these methods as the ops
	// above, with no string literal that names the op.
	{byName, "OpAcceptContract"},
	{byName, "OpNewNodeContract"},
	{byName, "OpRequestMembership"},
	{byName, "OpAcceptMembership"},
	{byName, "OpSetAppRegisterPolicy"},
	{byName, "OpSetSwarmJoinPolicy"},
	{byName, "OpSetSwarmInvitePolicy"},
	{byName, "OpSetContractAcceptPolicy"},
	// note: the astral-go clients and constructors of the ops above.
	{byName, "AcceptContract"},
	{byName, "NewNodeContract"},
	{byName, "RequestMembership"},
	{byName, "AcceptMembership"},
	// note: the nearby contact that read a peer's contract, and the pushes of
	// contracts and caller proofs that SwarmState sync replaced.
	{byName, "contactPeer"},
	{byName, "receiveSignedContract"},
	{byName, "checkPushedContract"},
	{byName, "sendCallerProof"},
	{byName, "pushProofOnce"},
	{byName, "pushActiveContract"},
}

// allowed are the files that may name a removed symbol, relative to the
// module root.
//
// why: this file lists every removed symbol.
var allowed = []string{filepath.Join("mod", "removed_symbols_test.go")}

// textDirs hold the scenario scripts and harness modules that the scan also
// reads as text, relative to the module root.
//
// why: the fixture of TestFindRemovedSymbolsReportsEachKind mirrors the
// module layout, so both scans read the same dirs and only the allow-list
// differs.
var textDirs = []string{filepath.Join("tests", "e2e"), filepath.Join("tests", "lib")}

// textExts are the extensions of the files read as text.
//
// note: prose (.md) is skipped, so a README may name the op it explains is
// gone.
var textExts = []string{".py", ".go", ".toml"}

// TestRemovedSymbolsAbsent fails when a symbol of legacySymbols, policySymbols
// or removedOps returns anywhere in the module's Go code, or one of their ops
// returns in a script under textDirs.
//
// note: two paths of the legacy ticket stay by design and are on no list (S5,
// default B). An Expulsion is pushed to its subject and to the nodes it voids
// alone (pushExpulsionTo), and a node accepts only one that voids it
// (receiveExpulsion). user.contract (OpContract) still serves the node's
// active contract to a directly linked peer, as a read for external clients. Option A of S5 would add the push of
// the node's own membership, and needs the legacy Done amended first.
func TestRemovedSymbolsAbsent(t *testing.T) {
	hits, files, err := findRemovedSymbols("..", allowed)
	if err != nil {
		t.Fatal(err)
	}
	// why: a scan that reads nothing passes vacuously.
	if files == 0 {
		t.Fatal("no files found under the module root")
	}
	for _, dir := range textDirs {
		if _, err := os.Stat(filepath.Join("..", dir)); err != nil {
			t.Fatalf("the scripts the scan reads as text moved: %v", err)
		}
	}
	for _, h := range hits {
		t.Errorf("%v: the removed %v %v is back", h.pos, h.kind, h.text)
	}
}

// TestFindRemovedSymbolsReportsEachKind runs the scan over a fixture holding
// one removed symbol of each kind, near misses, and copies in the places the
// scan skips. A script is read as text, and a Go driver is reported once.
func TestFindRemovedSymbolsReportsEachKind(t *testing.T) {
	root := t.TempDir()
	removed := "package a\n\nimport \"github.com/astralp2p/astral-go/api/policy\"\n\nfunc SyncNodesTask() {}\n\n" +
		"func f() {\n\tpolicy.Ask(nil)\n\t_ = \"user.relay_digest?issuer=x\"\n}\n"
	nearMisses := "package a\n\nimport \"github.com/astralp2p/astral-go/api/policyx\"\n\n" +
		"func g() {\n\tPushToSiblings()\n\tpolicies.Ask()\n\t_ = \"user.relay_digests\"\n}\n"
	script := "async def run(n):\n    await n.user.accept_membership(peer)\n    await n.user.accept_membership_all()\n"
	write(t, filepath.Join(root, "a", "removed.go"), removed)
	write(t, filepath.Join(root, "a", "near_misses.go"), nearMisses)
	write(t, filepath.Join(root, "a", "skipped.go"), removed)
	write(t, filepath.Join(root, "a", "testdata", "removed.go"), removed)
	write(t, filepath.Join(root, ".hidden", "removed.go"), removed)
	write(t, filepath.Join(root, "tests", "e2e", "s", "driver", "main.go"), removed)
	write(t, filepath.Join(root, "tests", "e2e", "s", "script.py"), script)
	write(t, filepath.Join(root, "tests", "e2e", "s", "README.md"), script)
	write(t, filepath.Join(root, "tests", "selftest", "script.py"), script)

	hits, files, err := findRemovedSymbols(root, []string{filepath.Join("a", "skipped.go")})
	if err != nil {
		t.Fatal(err)
	}
	if files != 4 {
		t.Errorf("scanned %d files, want 4", files)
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
		"main.go:3 import github.com/astralp2p/astral-go/api/policy",
		"main.go:5 identifier SyncNodesTask",
		"main.go:8 selector policy.Ask",
		"main.go:9 op name user.relay_digest",
		"script.py:2 op name user.accept_membership",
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

// findRemovedSymbols scans every file under root except the files in allow,
// given relative to root, and returns each removed symbol it finds, in file order,
// and the number of files scanned. It parses every Go file, and reads the
// scripts under textDirs as text for op names. It skips testdata, vendor and
// hidden directories.
func findRemovedSymbols(root string, allow []string) (hits []hit, files int, err error) {
	removed := map[symbol]bool{}
	for _, s := range slices.Concat(legacySymbols, policySymbols, removedOps) {
		removed[s] = true
	}
	ops := opPattern(removed)
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && path != root && skipsDir(d.Name()):
			return filepath.SkipDir
		case d.IsDir():
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || slices.Contains(allow, rel) {
			return err
		}
		text, isGo := readsAsText(rel), filepath.Ext(path) == ".go"
		var found []hit
		if text {
			found, err = findOpNames(path, ops)
		}
		if isGo && err == nil {
			var more []hit
			// why: the text scan already found the op names of this file.
			more, err = parseGo(fset, path, removed, !text)
			found = append(found, more...)
		}
		if text || isGo {
			files++
		}
		slices.SortFunc(found, func(a, b hit) int {
			return cmp.Or(cmp.Compare(a.pos.Line, b.pos.Line), cmp.Compare(a.pos.Column, b.pos.Column))
		})
		hits = append(hits, found...)
		return err
	})
	return hits, files, err
}

// parseGo returns each removed symbol in the Go file path, and op names only
// when withOps is set.
//
// note: the scan reads syntax, not types. policy.Ask is found by the name the
// package is imported as, and an op name by a string literal that holds the
// op, alone or before a query.
func parseGo(fset *token.FileSet, path string, removed map[symbol]bool, withOps bool) ([]hit, error) {
	f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var hits []hit
	ast.Inspect(f, func(n ast.Node) bool {
		if s, ok := symbolOf(n); ok && removed[s] && (withOps || s.kind != byOp) {
			hits = append(hits, hit{fset.Position(n.Pos()), s})
		}
		return true
	})
	return hits, nil
}

// findOpNames reads the file path as text and returns each op name that ops
// matches, by line.
func findOpNames(path string, ops *regexp.Regexp) ([]hit, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var hits []hit
	for i, line := range strings.Split(string(data), "\n") {
		for _, m := range ops.FindAllStringIndex(line, -1) {
			pos := token.Position{Filename: path, Line: i + 1, Column: m[0] + 1}
			hits = append(hits, hit{pos, symbol{byOp, line[m[0]:m[1]]}})
		}
	}
	return hits, nil
}

// opPattern matches each op name of removed as a whole word.
func opPattern(removed map[symbol]bool) *regexp.Regexp {
	var names []string
	for s := range removed {
		if s.kind == byOp {
			names = append(names, regexp.QuoteMeta(s.text))
		}
	}
	slices.Sort(names)
	return regexp.MustCompile(`\b(` + strings.Join(names, "|") + `)\b`)
}

// readsAsText reports whether the scan reads the file rel, relative to the
// module root, as text.
func readsAsText(rel string) bool {
	return slices.Contains(textExts, filepath.Ext(rel)) && slices.ContainsFunc(textDirs, func(dir string) bool {
		return strings.HasPrefix(rel, dir+string(filepath.Separator))
	})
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
