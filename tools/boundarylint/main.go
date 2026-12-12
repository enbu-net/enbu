// boundarylint enforces storage boundaries that keep destructive operations
// behind application-layer authorization and validation.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const module = "github.com/enbu-net/enbu/"

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	violations, err := run(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, violation := range violations {
		fmt.Fprintln(os.Stderr, violation)
	}
	if len(violations) > 0 {
		os.Exit(1)
	}
}

func run(root string) ([]string, error) {
	var violations []string
	for _, layer := range []string{appLayer, "cli", "desktop", repositoryLayer} {
		err := filepath.WalkDir(filepath.Join(root, layer), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			files := token.NewFileSet()
			file, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			violations = append(violations, inspect(files, file, layer, filepath.ToSlash(relative))...)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return violations, nil
}

func inspect(files *token.FileSet, file *ast.File, layer, path string) []string {
	var violations []string
	emit := func(position token.Pos, message string) {
		violations = append(violations, fmt.Sprintf("%s:%d: %s", path, files.Position(position).Line, message))
	}
	for _, spec := range file.Imports {
		importPath, _ := strconv.Unquote(spec.Path.Value)
		if layer != appLayer && layer != repositoryLayer && isStorageImplementation(importPath) {
			emit(spec.Pos(), "route workspace storage and signed history through app")
		}
	}
	if layer != appLayer && layer != repositoryLayer {
		return violations
	}
	for _, decl := range file.Decls {
		ast.Inspect(decl, func(node ast.Node) bool {
			if method, ok := node.(*ast.SelectorExpr); ok && method.Sel.Name == deleteMethod {
				emit(method.Pos(), "physical storage deletion must stay in a reviewed path using the retirement inventory")
			}
			// An allowed call is terminal. Referring to Delete as a value
			// anywhere else is rejected, including inside PruneAt.
			if call, ok := node.(*ast.CallExpr); ok && isRetirement(call, decl, path) {
				return false
			}
			return true
		})
	}
	return violations
}

func isRetirement(call *ast.CallExpr, decl ast.Decl, path string) bool {
	f, ok := decl.(*ast.FuncDecl)
	if !ok || f.Name.Name != "PruneAt" || path != repositoryLayer+"/retention.go" || len(call.Args) != 3 {
		return false
	}
	method, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != deleteMethod || !isImportedSelector(call.Args[1], "job", "Kind") {
		return false
	}
	addr, ok := call.Args[2].(*ast.CallExpr)
	if !ok || len(addr.Args) != 1 || !isImportedSelector(addr.Args[0], "job", "ID") {
		return false
	}
	name, ok := addr.Fun.(*ast.Ident)
	return ok && name.Name == "address"
}

func isImportedSelector(expr ast.Expr, alias, member string) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != member {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == alias
}

func isStorageImplementation(path string) bool {
	for _, root := range []string{module + "pkg/storage", module + repositoryLayer, "oras.land/oras-go/v2", "github.com/minio/minio-go/v7"} {
		if path == root || strings.HasPrefix(path, root+"/") {
			return true
		}
	}
	return false
}

const (
	repositoryLayer = "pkg/artifact/repository"
	appLayer        = "app"
	// deleteMethod is the name of Storage's physical deletion.
	deleteMethod = "Delete"
)
