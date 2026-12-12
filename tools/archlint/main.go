// archlint enforces the architecture rules golangci-lint cannot express: the
// pinned package graph and its layers, packages that stay free of side
// effects, the files that may start a process, use unsafe or read the
// environment, and file length.
// The rules live in rules.go.
//
// It reads every .go file whatever its build constraints, so one run covers
// every platform.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const module = "github.com/enbu-net/enbu"

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	files, err := load(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	violations := check(files)
	for _, violation := range violations {
		fmt.Fprintln(os.Stderr, violation)
	}
	if len(violations) > 0 {
		os.Exit(1)
	}
}

// file is what the rules need of one Go source file.
type file struct {
	path        string // slash-separated, relative to the repository root
	pkg         string // its directory, "." for the root
	test        bool   // a _test.go file
	imports     []importAt
	storeAccess int   // first direct use of an artifact repository or Store
	envReads    []int // lines that read the process environment
	codeLines   int
}

func (f file) artifactDecision() bool {
	return f.pkg == artifactPkg || f.pkg == artifactRepoPkg && slices.Contains(artifactDecisions, path.Base(f.path))
}

type importAt struct {
	path string
	line int
}

// skipDirs are never Go packages of this module.
var skipDirs = map[string]bool{".git": true, ".tmp": true, "node_modules": true, "testdata": true, "dist": true}

func load(root string) ([]file, error) {
	var files []file
	err := filepath.WalkDir(root, func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if rel == "." {
				return nil
			}
			if skipDirs[entry.Name()] || strings.HasPrefix(entry.Name(), ".") {
				return filepath.SkipDir
			}
			// A nested module (tools/wails3) has rules of its own.
			if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") {
			return nil
		}
		src, err := os.ReadFile(p) //nolint:gosec // a file of the repository being checked.
		if err != nil {
			return err
		}
		f, err := parseFile(rel, src)
		if err != nil {
			return err
		}
		files = append(files, f)
		return nil
	})
	return files, err
}

func parseFile(rel string, src []byte) (file, error) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
	if err != nil {
		return file{}, err
	}
	f := file{path: rel, pkg: path.Dir(rel), test: strings.HasSuffix(rel, "_test.go"), codeLines: codeLines(src)}
	osName := ""
	for _, spec := range parsed.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return file{}, err
		}
		f.imports = append(f.imports, importAt{path: p, line: fset.Position(spec.Pos()).Line})
		if p == osPackage {
			osName = osPackage
			if spec.Name != nil {
				osName = spec.Name.Name
			}
		}
	}
	f.inspectSelectors(fset, parsed, osName)
	return f, nil
}

func (f *file) inspectSelectors(fset *token.FileSet, parsed *ast.File, osName string) {
	decision := f.artifactDecision()
	if osName == "" && !decision {
		return
	}
	ast.Inspect(parsed, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		// A decision can reach the Store through a Workspace even
		// without importing pkg/storage in this file.
		if decision && f.storeAccess == 0 && (sel.Sel.Name == "repo" || sel.Sel.Name == "Store") {
			f.storeAccess = fset.Position(sel.Pos()).Line
		}
		if envReaders[sel.Sel.Name] {
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == osName {
				f.envReads = append(f.envReads, fset.Position(sel.Pos()).Line)
			}
		}
		return true
	})
}

// codeLines counts the lines that hold a token other than a comment.
func codeLines(src []byte) int {
	fset := token.NewFileSet()
	tf := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(tf, src, nil, 0)
	lines := map[int]bool{}
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.SEMICOLON && lit == "\n" {
			continue
		}
		first := tf.Line(pos)
		for l := first; l <= first+strings.Count(lit, "\n"); l++ {
			lines[l] = true
		}
	}
	return len(lines)
}

func check(files []file) []string {
	var violations []string
	emit := func(f file, line int, format string, args ...any) {
		violations = append(violations, fmt.Sprintf("%s:%d: %s", f.path, line, fmt.Sprintf(format, args...)))
	}
	seenLong, seenEnv := map[string]bool{}, map[string]bool{}
	for _, f := range files {
		checkImports(f, emit)
		if f.storeAccess != 0 {
			emit(f, f.storeAccess, "artifact protocol decisions may not access the repository or Store")
		}
		if len(f.envReads) > 0 && !f.test && rank(f.pkg) < rank(testDir) {
			seenEnv[f.path] = true
			if envFiles[f.path] == "" {
				emit(f, f.envReads[0], "reads the environment: only the files in envFiles (tools/archlint/rules.go) may; take the value as a parameter")
			}
		}
		if held, ok := longFiles[f.path]; ok {
			seenLong[f.path] = true
			if f.codeLines > held {
				emit(f, 1, "%d lines of code, more than the %d it is held to (tools/archlint/rules.go longFiles): split it", f.codeLines, held)
			} else if f.codeLines <= limit(f) {
				emit(f, 1, "%d lines of code, within the limit of %d: remove it from longFiles in tools/archlint/rules.go", f.codeLines, limit(f))
			}
		} else if f.codeLines > limit(f) {
			emit(f, 1, "%d lines of code, more than %d: split the file", f.codeLines, limit(f))
		}
	}
	for _, p := range sortedKeys(longFiles) {
		if !seenLong[p] {
			violations = append(violations, fmt.Sprintf("tools/archlint/rules.go: longFiles lists %s, which does not exist", p))
		}
	}
	for _, p := range sortedKeys(envFiles) {
		if !seenEnv[p] {
			violations = append(violations, fmt.Sprintf("tools/archlint/rules.go: envFiles lists %s, which reads no environment variable", p))
		}
	}
	return append(violations, checkGraph()...)
}

// osPackage is the import path, and default name, of package os.
const osPackage = "os"

// envReaders are the functions of os that read the process environment.
var envReaders = map[string]bool{"Getenv": true, "LookupEnv": true, "Environ": true}

func limit(f file) int {
	if f.test || hasPathPrefix(f.pkg, testDir) {
		return maxTestCodeLines
	}
	return maxCodeLines
}

func checkImports(f file, emit func(file, int, string, ...any)) {
	testCode := f.test || hasPathPrefix(f.pkg, testDir) || slices.Contains(testHelpers, f.pkg)
	for _, imp := range f.imports {
		switch {
		case imp.path == "os/exec" && !f.test && processFiles[f.path] == "":
			emit(f, imp.line, "starts a process: only the files in processFiles (tools/archlint/rules.go) may")
		case imp.path == "unsafe" && !f.test && unsafeFiles[f.path] == "":
			emit(f, imp.line, "imports unsafe: only the files in unsafeFiles (tools/archlint/rules.go) may")
		case imp.path == "testing" && !testCode:
			emit(f, imp.line, "imports testing outside a test or a test helper package")
		case hasPathPrefix(imp.path, "math/rand") && !testCode:
			emit(f, imp.line, "imports %s: use crypto/rand", imp.path)
		}
		if !f.test && slices.Contains(pure, f.pkg) && sideEffect(imp.path) {
			emit(f, imp.line, "%s is a pure package and may not import %s", f.pkg, imp.path)
		}
		target, ok := strings.CutPrefix(imp.path, module)
		if !ok || (target != "" && target[0] != '/') {
			continue
		}
		target = strings.TrimPrefix(target, "/")
		if target == "" {
			target = "."
		}
		if f.test {
			checkTestImport(f, imp, target, emit)
			continue
		}
		checkProductionImport(f, imp, target, emit)
	}
}

func checkProductionImport(f file, imp importAt, target string, emit func(file, int, string, ...any)) {
	if target == storagePkg && f.artifactDecision() {
		emit(f, imp.line, "artifact protocol decisions may not import pkg/storage")
		return
	}
	allowed, known := graph[f.pkg]
	switch {
	case !known && rank(f.pkg) < 6:
		emit(f, imp.line, "package %s is not in the pinned graph: add it to graph in tools/archlint/rules.go", f.pkg)
	case known && !slices.Contains(allowed, target):
		emit(f, imp.line, "%s may not import %s: the edge is not in graph (tools/archlint/rules.go)", f.pkg, target)
	}
}

// checkTestImport lets a test use its own layer, the layers below and the
// test helpers, never a layer above.
func checkTestImport(f file, imp importAt, target string, emit func(file, int, string, ...any)) {
	if slices.Contains(testHelpers, target) || hasPathPrefix(target, testDir) || rank(target) <= rank(f.pkg) {
		return
	}
	emit(f, imp.line, "a test of %s may not import %s, a higher layer", f.pkg, target)
}

// checkGraph keeps the pinned graph itself within the layers.
func checkGraph() []string {
	var violations []string
	for _, from := range sortedKeys(graph) {
		for _, to := range graph[from] {
			if _, ok := graph[to]; !ok {
				violations = append(violations, fmt.Sprintf("tools/archlint/rules.go: graph lets %s import %s, which is not in graph", from, to))
				continue
			}
			lower := rank(to) < rank(from)
			bothPkg := hasPathPrefix(from, pkgDir) && hasPathPrefix(to, pkgDir) && from != to
			if !lower && !bothPkg {
				violations = append(violations, fmt.Sprintf("tools/archlint/rules.go: graph lets %s import %s, against the layers", from, to))
			}
			if slices.Contains(pure, from) && !slices.Contains(pure, to) && to != clockPkg {
				violations = append(violations, fmt.Sprintf("tools/archlint/rules.go: pure package %s may import only pure packages and pkg/clock, not %s", from, to))
			}
		}
	}
	return violations
}

func sideEffect(importPath string) bool {
	for _, p := range sideEffectImports {
		if hasPathPrefix(importPath, p) {
			return true
		}
	}
	return false
}

func hasPathPrefix(p, prefix string) bool {
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Directories and packages the rules name.
const (
	testDir  = "test"
	pkgDir   = "pkg"
	clockPkg = "pkg/clock"
)
