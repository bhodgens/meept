package setternil

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
)

const doc = `check that Set* methods nil-guard their nilable parameters

A method whose name starts with Set, whose receiver is a pointer (*T), and
which has a parameter of pointer, interface, slice, map or func type must
contain a nil guard on that parameter ("if <param> == nil" or
"if <param> != nil" wrapping the use) before the first use of the parameter
in the method body. A parameter that is never used in the body is not
reported. Receiver nil checks are out of scope.

Diagnostic text: "setter <Type.Method> lacks nil guard for parameter <name>"
where <Type> is the receiver base type name without the pointer star.`

// Analyzer is the setternil analyzer entry point.
var Analyzer = &analysis.Analyzer{
	Name: "setternil",
	Doc:  doc,
	Run:  run,
}

func run(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || fn.Recv == nil || len(fn.Recv.List) == 0 {
				continue
			}
			if !strings.HasPrefix(fn.Name.Name, "Set") {
				continue
			}
			recvBase, ok := pointerReceiverBase(fn.Recv.List[0].Type)
			if !ok {
				continue
			}
			for _, param := range nilableParams(pass, fn.Type.Params) {
				firstUse := firstUsePos(fn.Body, param)
				if !firstUse.IsValid() {
					continue // never used in the body; nothing can deref it
				}
				if gp := guardPos(fn.Body, param); gp.IsValid() && gp <= firstUse {
					continue
				}
				pass.Reportf(fn.Name.Pos(), "setter %s.%s lacks nil guard for parameter %s", recvBase, fn.Name.Name, param)
			}
		}
	}
	return nil, nil //nolint:nilnil // go/analysis contract: run() returns a nil result when the analyzer produces no facts or diagnostics
}

// pointerReceiverBase returns the receiver base type name for a pointer
// receiver (*T) and reports whether the receiver is a pointer.
func pointerReceiverBase(expr ast.Expr) (string, bool) {
	star, ok := expr.(*ast.StarExpr)
	if !ok {
		return "", false
	}
	return baseTypeName(star.X)
}

func baseTypeName(expr ast.Expr) (string, bool) {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name, true
	case *ast.IndexExpr:
		return baseTypeName(e.X)
	case *ast.IndexListExpr:
		return baseTypeName(e.X)
	case *ast.ParenExpr:
		return baseTypeName(e.X)
	}
	return "", false
}

// nilableParams returns the names of parameters whose type is a pointer,
// interface, slice, map or func type.
func nilableParams(pass *analysis.Pass, params *ast.FieldList) []string {
	if params == nil {
		return nil
	}
	var names []string
	for _, field := range params.List {
		if !isNilable(pass, field.Type) {
			continue
		}
		for _, name := range field.Names {
			if name.Name == "_" {
				continue
			}
			names = append(names, name.Name)
		}
	}
	return names
}

func isNilable(pass *analysis.Pass, expr ast.Expr) bool {
	if expr == nil {
		return false
	}
	t := pass.TypesInfo.TypeOf(expr)
	if t == nil {
		return isNilableAST(expr)
	}
	if _, ok := t.(*types.TypeParam); ok {
		return false
	}
	switch t.Underlying().(type) {
	case *types.Pointer, *types.Interface, *types.Slice, *types.Map, *types.Signature:
		return true
	default:
		return false
	}
}

func isNilableAST(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.StarExpr, *ast.InterfaceType, *ast.ArrayType, *ast.MapType, *ast.FuncType:
		return true
	case *ast.ParenExpr:
		return isNilableAST(e.X)
	}
	return false
}

// firstUsePos returns the position of the first identifier occurrence of name
// in body that is a real use (not a selector field, struct literal key,
// label, or declaration name). token.NoPos means never used.
func firstUsePos(body *ast.BlockStmt, name string) token.Pos {
	first := token.NoPos
	var stack []ast.Node
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil {
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			return false
		}
		if first.IsValid() {
			return false
		}
		var parent ast.Node
		if len(stack) > 0 {
			parent = stack[len(stack)-1]
		}
		if id, ok := n.(*ast.Ident); ok && id.Name == name && isUseIdent(parent, id) {
			first = id.Pos()
			return false
		}
		stack = append(stack, n)
		return true
	})
	return first
}

func isUseIdent(parent ast.Node, id *ast.Ident) bool {
	switch p := parent.(type) {
	case *ast.SelectorExpr:
		return p.Sel != id
	case *ast.KeyValueExpr:
		return p.Key != id
	case *ast.LabeledStmt:
		return p.Label != id
	case *ast.BranchStmt:
		return p.Label != id
	case *ast.Field:
		return false
	case *ast.FuncType:
		return false
	case *ast.TypeSpec:
		return false
	}
	return true
}

// guardPos returns the earliest position of an "if <param> == nil" or
// "if <param> != nil" condition in body, or token.NoPos when there is none.
func guardPos(body *ast.BlockStmt, param string) token.Pos {
	earliest := token.NoPos
	ast.Inspect(body, func(n ast.Node) bool {
		ifStmt, ok := n.(*ast.IfStmt)
		if !ok || ifStmt.Cond == nil {
			return true
		}
		if p := nilGuardPos(ifStmt.Cond, param); p.IsValid() && (!earliest.IsValid() || p < earliest) {
			earliest = p
		}
		return true
	})
	return earliest
}

func nilGuardPos(expr ast.Expr, param string) token.Pos {
	found := token.NoPos
	ast.Inspect(expr, func(n ast.Node) bool {
		if found.IsValid() {
			return false
		}
		be, ok := n.(*ast.BinaryExpr)
		if !ok || (be.Op != token.EQL && be.Op != token.NEQ) {
			return true
		}
		if (isIdent(be.X, param) && isNil(be.Y)) || (isIdent(be.Y, param) && isNil(be.X)) {
			found = be.Pos()
			return false
		}
		return true
	})
	return found
}

func isIdent(expr ast.Expr, name string) bool {
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == name
}

func isNil(expr ast.Expr) bool {
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == "nil"
}
