package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var placeholderPattern = regexp.MustCompile(`\{([a-zA-Z0-9_]+)\}`)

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
	codes, violations, err := loadCodes(filepath.Join(root, "pkg", apperrPkg, "error.go"))
	if err != nil {
		return nil, err
	}

	usages := make(map[string]int)
	err = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			name := entry.Name()
			if name == ".git" || name == ".worktrees" || name == "node_modules" || name == "dist" {
				return filepath.SkipDir
			}
			return nil
		}
		normalized := string(filepath.Separator) + filepath.Clean(path)
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") ||
			strings.Contains(normalized, string(filepath.Separator)+"pkg"+string(filepath.Separator)+apperrPkg+string(filepath.Separator)) ||
			strings.Contains(normalized, string(filepath.Separator)+"tools"+string(filepath.Separator)+"apperrlint") {
			return nil
		}
		fileViolations, fileUsages, parseErr := inspectGoFile(root, path)
		if parseErr != nil {
			return parseErr
		}
		violations = append(violations, fileViolations...)
		for name, count := range fileUsages {
			usages[name] += count
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	for name := range codes {
		// These classifications are supplied and consumed by the shared boundary.
		if usages[name] == 0 && name != "CodeInternal" && name != "CodeUnavailable" {
			violations = append(violations, fmt.Sprintf("pkg/apperr/error.go: error code %s is unused in production code", name))
		}
	}

	translationViolations, err := inspectTranslations(root, codes)
	if err != nil {
		return nil, err
	}
	violations = append(violations, translationViolations...)
	sort.Strings(violations)
	return violations, nil
}

func loadCodes(path string) (map[string]string, []string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return nil, nil, err
	}
	codes := make(map[string]string)
	values := make(map[string]string)
	var violations []string
	for _, declaration := range file.Decls {
		gen, ok := declaration.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			valueSpec, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for index, name := range valueSpec.Names {
				if !strings.HasPrefix(name.Name, "Code") || len(valueSpec.Values) <= index {
					continue
				}
				literal, ok := valueSpec.Values[index].(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					continue
				}
				value, unquoteErr := strconv.Unquote(literal.Value)
				if unquoteErr != nil {
					return nil, nil, unquoteErr
				}
				if previous, exists := values[value]; exists {
					violations = append(violations, fmt.Sprintf("pkg/apperr/error.go: duplicate error code %q in %s and %s", value, previous, name.Name))
				}
				values[value] = name.Name
				codes[name.Name] = value
			}
		}
	}
	return codes, violations, nil
}

func inspectGoFile(root, path string) ([]string, map[string]int, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return nil, nil, err
	}
	relative, _ := filepath.Rel(root, path)
	var violations []string
	usages := make(map[string]int)

	ast.Inspect(file, func(node ast.Node) bool {
		switch current := node.(type) {
		case *ast.SelectorExpr:
			if strings.HasPrefix(current.Sel.Name, "Code") {
				usages[current.Sel.Name]++
			}
		case *ast.CallExpr:
			if isAppErrorConstructor(current) && len(current.Args) > 0 {
				index := 0
				if selectorName(current.Fun) == "Is" {
					index = 1
				}
				if len(current.Args) > index {
					if literal, ok := current.Args[index].(*ast.BasicLit); ok && literal.Kind == token.STRING {
						position := fset.Position(literal.Pos())
						violations = append(violations, fmt.Sprintf("%s:%d: error codes must use a declared constant", relative, position.Line))
					}
				}
			}
		case *ast.IfStmt:
			if containsErrorStringInspection(current.Cond) {
				position := fset.Position(current.Cond.Pos())
				violations = append(violations, fmt.Sprintf("%s:%d: do not inspect err.Error() to control behavior", relative, position.Line))
			}
		case *ast.FuncDecl:
			if requiresAppNormalization(current) && !hasNormalizeDefer(current.Body) {
				position := fset.Position(current.Pos())
				violations = append(violations, fmt.Sprintf("%s:%d: exported app operation %s must defer apperr.NormalizeInto", relative, position.Line, current.Name.Name))
			}
			if isDesktopBindingMethod(relative, current) && returnsError(current) && !callsBindingHelper(current.Body) {
				position := fset.Position(current.Pos())
				violations = append(violations, fmt.Sprintf("%s:%d: exported desktop.Service method %s must return its error through withRepo, withRepoResult, publicError or publicInto", relative, position.Line, current.Name.Name))
			}
		}
		return true
	})
	return violations, usages, nil
}

// apperrPkg is the name of the package that defines AppError.
const apperrPkg = "apperr"
