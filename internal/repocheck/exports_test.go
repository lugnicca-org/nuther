package repocheck

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestExportedFunctionsHaveProductionCallers fails when an exported top-level
// function is referenced only from _test.go files. Such a function is dead in
// the shipped binary while its own tests keep it green, so it reads like a
// supported API and gets copied. Matching is by name across the whole module,
// so it never flags a function that is really used; methods are skipped because
// interfaces call them without naming them.
func TestExportedFunctionsHaveProductionCallers(t *testing.T) {
	root := moduleRoot(t)
	type funcDecl struct {
		name string
		pos  token.Position
	}
	var decls []funcDecl
	referenced := map[string]bool{}

	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		declNames := map[*ast.Ident]bool{}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil {
				continue
			}
			declNames[fn.Name] = true
			if fn.Name.IsExported() {
				decls = append(decls, funcDecl{fn.Name.Name, fset.Position(fn.Pos())})
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && !declNames[id] {
				referenced[id.Name] = true
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk module sources: %v", err)
	}
	if len(decls) == 0 {
		t.Fatalf("found no exported functions under %s; the walk is broken", root)
	}

	var testOnly []string
	for _, d := range decls {
		if referenced[d.name] {
			continue
		}
		rel, err := filepath.Rel(root, d.pos.Filename)
		if err != nil {
			rel = d.pos.Filename
		}
		testOnly = append(testOnly, fmt.Sprintf("%s:%d: %s", filepath.ToSlash(rel), d.pos.Line, d.name))
	}
	sort.Strings(testOnly)
	for _, f := range testOnly {
		t.Errorf("%s is never called outside tests: delete it, or move it into a _test.go file if only tests need it", f)
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}
