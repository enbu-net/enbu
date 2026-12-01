package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"iter"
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
	names := make(map[string]string) // value -> the constant that declared it
	var violations []string
	for name, literal := range codeLiterals(file) {
		value, err := strconv.Unquote(literal.Value)
		if err != nil {
			return nil, nil, err
		}
		if previous, exists := names[value]; exists {
			violations = append(violations, fmt.Sprintf("pkg/apperr/error.go: duplicate error code %q in %s and %s", value, previous, name))
		}
		names[value] = name
		codes[name] = value
	}
	return codes, violations, nil
}

// codeLiterals yields each Code* constant of file declared as a string
// literal, in source order.
func codeLiterals(file *ast.File) iter.Seq2[string, *ast.BasicLit] {
	return func(yield func(string, *ast.BasicLit) bool) {
		for _, declaration := range file.Decls {
			gen, ok := declaration.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				valueSpec, ok := spec.(*ast.ValueSpec)
				if ok && !yieldCodeLiterals(valueSpec, yield) {
					return
				}
			}
		}
	}
}

// yieldCodeLiterals yields the Code* names of spec given string literals;
// false when yield asked to stop.
func yieldCodeLiterals(spec *ast.ValueSpec, yield func(string, *ast.BasicLit) bool) bool {
	for index, name := range spec.Names {
		if !strings.HasPrefix(name.Name, "Code") || len(spec.Values) <= index {
			continue
		}
		literal, ok := spec.Values[index].(*ast.BasicLit)
		if ok && literal.Kind == token.STRING && !yield(name.Name, literal) {
			return false
		}
	}
	return true
}

// goFileInspection collects what one Go file breaks, and which codes it uses.
type goFileInspection struct {
	fset       *token.FileSet
	relative   string
	violations []string
	usages     map[string]int
}

func inspectGoFile(root, path string) ([]string, map[string]int, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return nil, nil, err
	}
	relative, _ := filepath.Rel(root, path)
	in := &goFileInspection{fset: fset, relative: relative, usages: make(map[string]int)}
	ast.Inspect(file, in.visit)
	return in.violations, in.usages, nil
}

func (in *goFileInspection) report(pos token.Pos, format string, args ...any) {
	line := in.fset.Position(pos).Line
	in.violations = append(in.violations, fmt.Sprintf("%s:%d: ", in.relative, line)+fmt.Sprintf(format, args...))
}

func (in *goFileInspection) visit(node ast.Node) bool {
	switch current := node.(type) {
	case *ast.SelectorExpr:
		if strings.HasPrefix(current.Sel.Name, "Code") {
			in.usages[current.Sel.Name]++
		}
	case *ast.CallExpr:
		if literal := codeLiteralArgument(current); literal != nil {
			in.report(literal.Pos(), "error codes must use a declared constant")
		}
	case *ast.IfStmt:
		if containsErrorStringInspection(current.Cond) {
			in.report(current.Cond.Pos(), "do not inspect err.Error() to control behavior")
		}
	case *ast.FuncDecl:
		in.checkFunc(current)
	}
	return true
}

// codeLiteralArgument returns the string literal an apperr constructor got
// as its code, or nil.
func codeLiteralArgument(call *ast.CallExpr) *ast.BasicLit {
	if !isAppErrorConstructor(call) {
		return nil
	}
	index := 0
	if selectorName(call.Fun) == "Is" {
		index = 1
	}
	if len(call.Args) <= index {
		return nil
	}
	if literal, ok := call.Args[index].(*ast.BasicLit); ok && literal.Kind == token.STRING {
		return literal
	}
	return nil
}

func (in *goFileInspection) checkFunc(fn *ast.FuncDecl) {
	if requiresAppNormalization(fn) && !hasNormalizeDefer(fn.Body) {
		in.report(fn.Pos(), "exported app operation %s must defer apperr.NormalizeInto", fn.Name.Name)
	}
	if isDesktopBindingMethod(in.relative, fn) && returnsError(fn) && !callsBindingHelper(fn.Body) {
		in.report(fn.Pos(), "exported desktop.Service method %s must return its error through withRepo, withRepoResult, publicError or publicInto", fn.Name.Name)
	}
}

// apperrPkg is the name of the package that defines AppError.
const apperrPkg = "apperr"
