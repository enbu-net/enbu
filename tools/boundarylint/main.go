// boundarylint checks how clients reach Artifact operations and where
// storage may be modified.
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
	if layer != appLayer && layer != repositoryLayer {
		inspectClient(file, emit)
		return violations
	}
	for _, decl := range file.Decls {
		ast.Inspect(decl, func(node ast.Node) bool {
			if method, ok := node.(*ast.SelectorExpr); ok {
				if layer == appLayer && rawStoreMethod(method.Sel.Name) && !appTransport(path, decl, method) {
					emit(method.Pos(), "route Artifact reads and publication through the repository")
				}
				if method.Sel.Name == deleteMethod {
					emit(method.Pos(), "physical storage deletion must stay in a reviewed path using the retirement inventory")
				}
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
	if !ok || f.Name.Name != "PruneAt" || receiver(f) != "Workspace" || path != repositoryLayer+"/retention.go" || len(call.Args) != 3 {
		return false
	}
	method, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != deleteMethod || !isSelector(call.Args[1], "job", "Kind") {
		return false
	}
	recv, ok := method.X.(*ast.SelectorExpr)
	ctx, ctxOK := call.Args[0].(*ast.Ident)
	if !ok || recv.Sel.Name != "Store" || !isSelector(recv.X, "w", "repo") || !ctxOK || ctx.Name != "ctx" {
		return false
	}
	addr, ok := call.Args[2].(*ast.CallExpr)
	if !ok || len(addr.Args) != 1 || !isSelector(addr.Args[0], "job", "ID") {
		return false
	}
	name, ok := addr.Fun.(*ast.Ident)
	return ok && name.Name == "address"
}

func isSelector(expr ast.Expr, alias, member string) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != member {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == alias
}

func isStorageImplementation(path string) bool {
	for _, root := range []string{module + "pkg/storage", module + repositoryLayer, "github.com/fxamacker/cbor", "oras.land/oras-go/v2", "github.com/minio/minio-go/v7"} {
		if path == root || strings.HasPrefix(path, root+"/") {
			return true
		}
	}
	return false
}

// The app implements a local metadata cache and stages or resends the
// exact objects of a management attempt. Other operations go through
// repository methods, including ordinary edits and history reads.
func appTransport(path string, decl ast.Decl, sel *ast.SelectorExpr) bool {
	f, ok := decl.(*ast.FuncDecl)
	if !ok {
		return false
	}
	// The management frame cache is itself a Store in front of the
	// backend: its methods pass each call on, listing included.
	if path == "app/artifact_management_cache.go" {
		return receiver(f) == "managementCache"
	}
	if sel.Sel.Name == "Discover" {
		return false
	}
	switch path {
	case "app/artifact_cache.go":
		return receiver(f) == "artifactMetadataStore" && f.Name.Name == fetchHead &&
			(sel.Sel.Name == fetchHead || isSelector(sel.X, "s", "cache"))
	case "app/artifact_management.go":
		return receiver(f) == "controlAttempt" && f.Name.Name == "send" ||
			receiver(f) == "controlOutput" && f.Name.Name == publish && sel.Sel.Name == publish
	}
	return false
}

func receiver(f *ast.FuncDecl) string {
	if f.Recv == nil {
		return ""
	}
	ptr, ok := f.Recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return ""
	}
	if typ, ok := ptr.X.(*ast.Ident); ok {
		return typ.Name
	}
	return ""
}

func rawStoreMethod(name string) bool {
	switch name {
	case publish, "Discover", fetchHead:
		return true
	}
	return false
}

func inspectClient(file *ast.File, emit func(token.Pos, string)) {
	alias := ""
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		switch {
		case isStorageImplementation(path):
			emit(spec.Pos(), "route workspace storage and signed history through app")
		case path == module+"pkg/artifact":
			alias = "artifact"
			if spec.Name != nil {
				alias = spec.Name.Name
			}
			if alias == "." {
				emit(spec.Pos(), "use qualified Artifact values in clients")
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		name := sel.Sel.Name
		if rawStoreMethod(name) || name == "OpenStorage" {
			emit(sel.Pos(), "route workspace storage and signed history through app")
		}
		if ident, ok := sel.X.(*ast.Ident); ok && ident.Name == alias {
			switch name {
			case "ID", "Digest", "Version", "Metadata", "ErrInvalid": // command arguments and their validation
			default:
				emit(sel.Pos(), "route Artifact decisions through app")
			}
		}
		return true
	})
}

const (
	repositoryLayer = "pkg/artifact/repository"
	appLayer        = "app"
	// deleteMethod is the name of Storage's physical deletion.
	deleteMethod = "Delete"
	fetchHead    = "FetchHead"
	publish      = "Publish"
)
