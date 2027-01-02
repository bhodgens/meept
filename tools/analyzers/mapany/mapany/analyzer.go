package mapany

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"
	"sort"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

const doc = `ratchet new map[string]any occurrences in seam packages

This analyzer counts map[string]any and map[string]interface{} (zero-method
interface) type expressions per owner in the named seam packages. Owners are
"pkgvar" for type expressions outside any FuncDecl, the function name for a
free function, and Type.Method for a method (receiver base type, pointer
stripped).

Existing stock is tolerated through a per-owner baseline file; any new owner
or count above baseline is reported. A missing or malformed baseline file is
an error (fail closed).`

// SeamPackages is the default C2 seam package scope for the ratchet.
var SeamPackages = []string{
	"github.com/bhodgens/meept/internal/rpc",
	"github.com/bhodgens/meept/internal/comm/http",
	"github.com/bhodgens/meept/internal/config",
}

const defaultBaselinePath = "tools/analyzers/mapany/baseline.txt"

var (
	baselinePath string
	seamPkgsFlag string
)

// Analyzer is the mapany analyzer entry point.
var Analyzer = &analysis.Analyzer{
	Name:     "mapany",
	Doc:      doc,
	Requires: []*analysis.Analyzer{inspect.Analyzer},
	Run:      run,
}

func init() {
	Analyzer.Flags.StringVar(&baselinePath, "baseline", defaultBaselinePath,
		"path to the per-owner mapany baseline file (required; missing file fails closed)")
	Analyzer.Flags.StringVar(&seamPkgsFlag, "seampkgs", strings.Join(SeamPackages, ","),
		"comma-separated import paths of seam packages to ratchet")
}

type finding struct {
	pos token.Pos
	msg string
}

func run(pass *analysis.Pass) (any, error) {
	seams := splitList(seamPkgsFlag)
	pkgPath := pass.Pkg.Path()
	if !seams[pkgPath] {
		return nil, nil //nolint:nilnil // go/analysis contract: nil result for out-of-scope packages
	}

	baseline, err := LoadBaseline(baselinePath)
	if err != nil {
		return nil, err
	}

	insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	positionsByOwner := make(map[string][]token.Pos)

	insp.WithStack([]ast.Node{(*ast.FuncDecl)(nil), (*ast.GenDecl)(nil)}, func(n ast.Node, push bool, stack []ast.Node) bool {
		if !push {
			return true
		}
		// Only top-level file declarations own type expressions; skip
		// declarations nested inside function bodies (DeclStmt).
		if len(stack) < 2 {
			return true
		}
		if _, ok := stack[len(stack)-2].(*ast.File); !ok {
			return true
		}
		switch d := n.(type) {
		case *ast.FuncDecl:
			owner := funcOwner(d)
			positionsByOwner[owner] = append(positionsByOwner[owner], collectMapTypes(d)...)
		case *ast.GenDecl:
			positionsByOwner["pkgvar"] = append(positionsByOwner["pkgvar"], collectMapTypes(d)...)
		}
		return true
	})

	owners := make([]string, 0, len(positionsByOwner))
	for owner := range positionsByOwner {
		owners = append(owners, owner)
	}
	sort.Strings(owners)

	var findings []finding
	for _, owner := range owners {
		positions := positionsByOwner[owner]
		slices.Sort(positions)
		count := len(positions)
		allowed := baseline[pkgPath+" "+owner]
		if count <= allowed {
			continue
		}
		msg := fmt.Sprintf("new map[string]any in seam package %s: %s baseline %d, now %d",
			pkgPath, owner, allowed, count)
		for _, pos := range positions[allowed:] {
			findings = append(findings, finding{pos: pos, msg: msg})
		}
	}

	sort.Slice(findings, func(i, j int) bool {
		if findings[i].pos != findings[j].pos {
			return findings[i].pos < findings[j].pos
		}
		return findings[i].msg < findings[j].msg
	})
	for _, f := range findings {
		pass.Reportf(f.pos, "%s", f.msg)
	}

	return nil, nil //nolint:nilnil // go/analysis contract: nil result when no facts are produced
}

// splitList parses a comma-separated list, trimming blanks.
func splitList(s string) map[string]bool {
	out := make(map[string]bool)
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out[part] = true
		}
	}
	return out
}

// collectMapTypes returns the positions of counted map type expressions in node.
func collectMapTypes(node ast.Node) []token.Pos {
	var out []token.Pos
	ast.Inspect(node, func(n ast.Node) bool {
		mt, ok := n.(*ast.MapType)
		if !ok {
			return true
		}
		if countedMapType(mt) {
			out = append(out, mt.Pos())
		}
		return true
	})
	return out
}

// countedMapType reports whether mt is map[string]any or a zero-method
// map[string]interface{} (B2-1).
func countedMapType(mt *ast.MapType) bool {
	key, ok := mt.Key.(*ast.Ident)
	if !ok || key.Name != "string" {
		return false
	}
	switch v := mt.Value.(type) {
	case *ast.Ident:
		return v.Name == "any"
	case *ast.InterfaceType:
		return v.Methods == nil || len(v.Methods.List) == 0
	}
	return false
}

// funcOwner returns "FuncName" for free functions and "Type.Method" for
// methods (receiver base type name, pointer stripped).
func funcOwner(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	return recvBaseName(fn.Recv.List[0].Type) + "." + fn.Name.Name
}

func recvBaseName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return recvBaseName(t.X)
	case *ast.ParenExpr:
		return recvBaseName(t.X)
	case *ast.IndexExpr:
		return recvBaseName(t.X)
	case *ast.IndexListExpr:
		return recvBaseName(t.X)
	case *ast.Ident:
		return t.Name
	}
	return "pkgvar"
}
