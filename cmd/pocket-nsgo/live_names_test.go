package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoUnitTestNamedLive checks that only real-server tests use the TestLive prefix.
func TestNoUnitTestNamedLive(t *testing.T) {
	allowed := map[string]bool{"TestLive": true, "TestLiveDemo": true, "TestLiveTerminal": true}
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no *_test.go files found in the package directory")
	}
	fset := token.NewFileSet()
	for _, path := range files {
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "TestLive") || allowed[fn.Name.Name] {
				continue
			}
			t.Errorf("%s: %s: names that start with TestLive run in make live's real window; rename the unit test", fset.Position(fn.Pos()), fn.Name.Name)
		}
	}
}
