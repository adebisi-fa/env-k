package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// TestAllGraphAPICallsUseRetryingBoundary guards the stale-graph contract:
// every graph API post must go through postAPI so a 400 "client graph outdated"
// refreshes and retries exactly that call. A new direct api.postAPIAction call
// in a handler would silently bypass recovery again.
func TestAllGraphAPICallsUseRetryingBoundary(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var violations []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "postAPIAction" {
					return true
				}
				// The retry wrapper is the one place allowed to call it directly.
				if fn.Name.Name != "postAPI" {
					pos := fset.Position(call.Pos())
					violations = append(violations, pos.String()+" in "+fn.Name.Name)
				}
				return true
			})
		}
	}
	if len(violations) > 0 {
		t.Fatalf("graph API calls bypass postAPI retry wrapper: %v", violations)
	}
}
