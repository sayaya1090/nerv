package arch_test

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"strings"
	"testing"
)

// Optional implementations live outside Core. Reserve these subtrees even
// inside Core so moving an implementation inward cannot evade the import rule.
func coreImportAllowed(pkg string) bool {
	if !strings.Contains(pkg, ".") {
		return true
	}
	rest, ok := strings.CutPrefix(pkg, modulePrefix+"internal/core/")
	if !ok {
		return false
	}
	root, _, _ := strings.Cut(rest, "/")
	switch root {
	case "plugin", "plugins", "feature", "features", "optional":
		return rest == root+"/contract" || rest == root+"/contracts"
	}
	return true
}

const (
	storageAdvice = "move filesystem access to an adapter and pass the result to Core"
	clockAdvice   = "pass the evaluation time to Core"
	processAdvice = "use a purpose-specific port and launch the process in an adapter"
)

func advice(core bool, pkg, name string) string {
	if !core {
		if pkg == "os/exec" {
			switch name {
			case "Command", "CommandContext", "Run", "Start", "CombinedOutput", "Output":
				return processAdvice
			}
		}
		return ""
	}
	switch pkg {
	case "time":
		if name == "Now" {
			return clockAdvice
		}
	case "os":
		switch name {
		case "Open", "OpenFile", "OpenRoot", "OpenInRoot", "Create", "CreateTemp", "ReadFile", "WriteFile", "ReadDir", "Readlink", "Read", "ReadAt", "ReadFrom",
			"Readdir", "Readdirnames", "Write", "WriteAt", "WriteString", "WriteTo", "Seek", "Sync", "Truncate", "Stat", "Lstat",
			"Chmod", "Chown", "Lchown", "Chtimes", "Mkdir", "MkdirAll", "MkdirTemp", "Remove", "RemoveAll", "Rename", "Link", "Symlink",
			"Getwd", "Chdir", "DirFS", "Executable":
			return storageAdvice
		}
	case "path/filepath":
		switch name {
		case "Abs", "EvalSymlinks", "Glob", "Walk", "WalkDir":
			return storageAdvice
		}
	case "io/fs":
		switch name {
		case "Stat", "ReadFile", "ReadDir", "ReadLink", "Lstat", "WalkDir", "Glob", "Open":
			return storageAdvice
		}
	case "io/ioutil":
		if name != "ReadAll" && name != "NopCloser" {
			return storageAdvice
		}
	case "syscall":
		switch name {
		case "Open", "Openat", "Read", "Write", "Stat", "Lstat", "Fstat", "Unlink", "Mkdir", "Rename", "Readlink", "Chdir", "Rmdir":
			return storageAdvice
		}
	}
	return ""
}

// Check individual files regardless of GOOS/build constraints. Resolve only
// relevant standard packages. Unrelated project declarations and platform
// symbols may be unavailable. Failure to load a checked package is fatal.
type effectImports struct {
	std types.Importer
	err error
}

func relevant(pkg string) bool {
	switch pkg {
	case "os", "os/exec", "time", "path/filepath", "io/fs", "io/ioutil", "syscall":
		return true
	}
	return false
}

func (i *effectImports) Import(pkg string) (*types.Package, error) {
	if !relevant(pkg) {
		return nil, fmt.Errorf("unrelated import %s", pkg)
	}
	p, err := i.std.Import(pkg)
	if err != nil {
		i.err = err
	}
	return p, err
}

type effect struct {
	file, function, expression string
}
type finding struct {
	effect
	line        int
	symbol, fix string
}

func (f finding) String() string {
	return fmt.Sprintf("%s:%d: %s in %s (%s): %s", f.file, f.line, f.expression, f.function, f.symbol, f.fix)
}

func scanEffects(t *testing.T, std types.Importer, path string, src []byte) []finding {
	t.Helper()
	core := strings.HasPrefix(path, "internal/core/")
	if !core && !strings.HasPrefix(path, "internal/app/") || strings.HasSuffix(path, "_test.go") {
		return nil
	}
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, path, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	needed := false
	for _, imp := range file.Imports {
		pkg := importPath(t, imp)
		if core && relevant(pkg) || !core && pkg == "os/exec" {
			needed = true
		}
	}
	if !needed {
		return nil
	}
	imports := &effectImports{std: std}
	config := types.Config{Importer: imports, Error: func(error) {}}
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}}
	_, _ = config.Check(file.Name.Name, set, []*ast.File{file}, info)
	if imports.err != nil {
		t.Fatalf("%s: %v", path, imports.err)
	}
	var out []finding
	for _, decl := range file.Decls {
		function := "package scope"
		if fd, ok := decl.(*ast.FuncDecl); ok {
			function = fd.Name.Name
		}
		// Check function values too (e.g. launch := exec.Command).
		ast.PreorderStack(decl, nil, func(n ast.Node, stack []ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			obj, ok := info.Uses[id].(*types.Func)
			if !ok || obj.Pkg() == nil {
				return true
			}
			pkg := obj.Pkg().Path()
			fix := advice(core, pkg, obj.Name())
			if fix == "" {
				return true
			}
			var expr ast.Node = id
			for j := len(stack) - 1; j >= 0; j-- {
				switch parent := stack[j].(type) {
				case *ast.SelectorExpr:
					if parent.Sel == expr {
						expr = parent
						continue
					}
				case *ast.ParenExpr:
					expr = parent
					continue
				case *ast.CallExpr:
					if parent.Fun == expr {
						expr = parent
					}
				}
				break
			}
			var buf bytes.Buffer
			if err := format.Node(&buf, set, expr); err != nil {
				t.Fatal(err)
			}
			out = append(out, finding{effect{path, function, buf.String()}, set.PositionFor(id.Pos(), false).Line, pkg + "." + obj.Name(), fix})
			return true
		})
	}
	return out
}

func TestLayerEffects(t *testing.T) {
	root := os.DirFS("../..")
	std := importer.Default()
	var found []finding
	for _, dir := range []string{"internal/core", "internal/app"} {
		err := fs.WalkDir(root, dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := fs.ReadFile(root, path)
			if err != nil {
				return err
			}
			found = append(found, scanEffects(t, std, path, src)...)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := fs.Stat(root, "internal/port/harness_session.go")
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, msg := range checkEffects(found, reviewedCalls(os.IsNotExist(err))) {
		t.Error(msg)
	}
}
