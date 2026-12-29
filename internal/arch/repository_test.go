package arch_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Git subprocesses belong to adapters. Other App subprocesses (e.g. approved
// release scripts) are outside the scope of this guard.
func TestAppDoesNotLaunchGit(t *testing.T) {
	files, err := filepath.Glob("../app/*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("cannot scan app", err)
	}
	fs := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fs, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			index := 0
			switch sel.Sel.Name {
			case "CommandContext":
				index = 1
			case "Command":
			default:
				return true
			}
			if len(call.Args) <= index {
				return true
			}
			lit, ok := call.Args[index].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			name, _ := strconv.Unquote(lit.Value)
			if filepath.Base(name) == "git" {
				t.Errorf("%s: use a repository port", fs.Position(call.Pos()))
			}
			return true
		})
	}
}
