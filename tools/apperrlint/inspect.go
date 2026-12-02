package main

import (
	"go/ast"
	"path/filepath"
)

// isDesktopBindingMethod reports whether function is bound for the frontend:
// an exported method of desktop.Service.
func isDesktopBindingMethod(relative string, function *ast.FuncDecl) bool {
	return filepath.ToSlash(filepath.Dir(relative)) == "desktop" && function.Recv != nil &&
		function.Name.IsExported() && receiverTypeName(function.Recv) == "Service"
}

func receiverTypeName(receiver *ast.FieldList) string {
	for _, field := range receiver.List {
		switch value := field.Type.(type) {
		case *ast.StarExpr:
			if ident, ok := value.X.(*ast.Ident); ok {
				return ident.Name
			}
		case *ast.Ident:
			return value.Name
		}
	}
	return ""
}

// returnsError reports whether the last result is an error, which a bound
// method must normalize before it reaches the frontend.
func returnsError(function *ast.FuncDecl) bool {
	results := function.Type.Results
	if results == nil || len(results.List) == 0 {
		return false
	}
	ident, ok := results.List[len(results.List)-1].Type.(*ast.Ident)
	return ok && ident.Name == "error"
}

func callsBindingHelper(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return !found
		}
		name := selectorName(call.Fun)
		if name == "" {
			if ident, identOK := call.Fun.(*ast.Ident); identOK {
				name = ident.Name
			}
		}
		switch name {
		case "withRepo", "withRepoResult", "publicError", "publicInto":
			found = true
		}
		return !found
	})
	return found
}

func isAppErrorConstructor(call *ast.CallExpr) bool {
	switch selectorName(call.Fun) {
	case "New", "Wrap", "Is":
		selector, ok := call.Fun.(*ast.SelectorExpr)
		ident, identOK := selector.X.(*ast.Ident)
		return ok && identOK && ident.Name == apperrPkg
	default:
		return false
	}
}

func selectorName(expr ast.Expr) string {
	if selector, ok := expr.(*ast.SelectorExpr); ok {
		return selector.Sel.Name
	}
	return ""
}

func containsErrorStringInspection(expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if ok && selectorName(call.Fun) == "Error" {
			found = true
		}
		return !found
	})
	return found
}

func requiresAppNormalization(function *ast.FuncDecl) bool {
	if function.Recv == nil || !function.Name.IsExported() || function.Type.Results == nil {
		return false
	}
	isApp := false
	for _, field := range function.Recv.List {
		switch receiver := field.Type.(type) {
		case *ast.StarExpr:
			ident, ok := receiver.X.(*ast.Ident)
			isApp = ok && ident.Name == "App"
		case *ast.Ident:
			isApp = receiver.Name == "App"
		}
	}
	if !isApp {
		return false
	}
	for _, result := range function.Type.Results.List {
		if ident, ok := result.Type.(*ast.Ident); ok && ident.Name == "error" {
			return true
		}
	}
	return false
}

func hasNormalizeDefer(body *ast.BlockStmt) bool {
	for _, statement := range body.List {
		deferStatement, ok := statement.(*ast.DeferStmt)
		if !ok {
			continue
		}
		selector, ok := deferStatement.Call.Fun.(*ast.SelectorExpr)
		if !ok {
			continue
		}
		ident, identOK := selector.X.(*ast.Ident)
		if identOK && ident.Name == apperrPkg && selector.Sel.Name == "NormalizeInto" {
			return true
		}
	}
	return false
}
