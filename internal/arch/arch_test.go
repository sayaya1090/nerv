package arch_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/ledger"
)

const modulePrefix = "github.com/sayaya1090/nerv/"

// TestHexagonalLayering enforces compile-time-like architectural boundaries across all .go files:
//   - internal/core and internal/port MUST NOT import internal/app or internal/adapter or external modules.
//   - internal/app MUST NOT import internal/adapter.
func TestHexagonalLayering(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", ".."))
	fset := token.NewFileSet()

	filesChecked := 0
	importsChecked := 0

	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		filesChecked++
		f, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", path, parseErr)
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)

		for _, imp := range f.Imports {
			importsChecked++
			pkg := strings.Trim(imp.Path.Value, `"`)
			switch {
			case strings.HasPrefix(rel, "internal/core/"):
				if strings.Contains(pkg, ".") && !strings.HasPrefix(pkg, modulePrefix+"internal/core/") {
					t.Errorf("layer violation: %s imports non-core package %q", rel, pkg)
				}
			case strings.HasPrefix(rel, "internal/port/"):
				if strings.Contains(pkg, ".") && !strings.HasPrefix(pkg, modulePrefix+"internal/core/") && !strings.HasPrefix(pkg, modulePrefix+"internal/port") {
					t.Errorf("layer violation: %s imports forbidden package %q", rel, pkg)
				}
			case strings.HasPrefix(rel, "internal/app/"):
				if strings.HasPrefix(pkg, modulePrefix+"internal/adapter/") {
					t.Errorf("layer violation: %s imports adapter package %q", rel, pkg)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if filesChecked < 12 || importsChecked < 25 {
		t.Fatalf("scanner self-check failed: checked only %d files and %d imports", filesChecked, importsChecked)
	}
}

// TestContractsEventVocabularyParity verifies that every Global and Case event type
// documented in docs/CONTRACTS.md §1.1 & §1.2 matches internal/core/ledger/event.go 1:1.
func TestContractsEventVocabularyParity(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "CONTRACTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)

	reRow := regexp.MustCompile("(?m)^\\|[^|]*\\|\\s*`([a-z]+\\.[a-z_]+)`\\s*\\|")
	matches := reRow.FindAllStringSubmatch(doc, -1)
	if len(matches) == 0 {
		t.Fatal("vocab scanner self-check failed: found 0 event rows in docs/CONTRACTS.md")
	}

	var docEvents []string
	for _, m := range matches {
		docEvents = append(docEvents, m[1])
	}
	slices.Sort(docEvents)

	var codeEvents []string
	for _, tp := range ledger.GlobalFactTypes() {
		codeEvents = append(codeEvents, string(tp))
	}
	for _, tp := range ledger.CaseFactTypes() {
		codeEvents = append(codeEvents, string(tp))
	}
	slices.Sort(codeEvents)

	if !slices.Equal(docEvents, codeEvents) {
		t.Fatalf("event vocabulary drift between docs/CONTRACTS.md and code:\n  docs: %v\n  code: %v", docEvents, codeEvents)
	}
}

// TestDocumentationLinksAndUseCaseTestRefs ensures all relative Markdown links across the repository
// resolve on disk and every Go test function cited in docs/USECASES.md exists in *_test.go.
func TestDocumentationLinksAndUseCaseTestRefs(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", ".."))

	// Collect all real Go Test* functions across *_test.go files.
	realTests := make(map[string]bool)
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			t.Fatalf("parse test file %s: %v", path, parseErr)
		}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") {
				realTests[fn.Name.Name] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	mdFiles := []string{
		"README.md",
		"docs/REQUIREMENTS.md",
		"docs/ARCHITECTURE.md",
		"docs/UX_DESIGN.md",
		"docs/CONTRACTS.md",
		"docs/CLASS_DIAGRAM.md",
		"docs/USECASES.md",
		"docs/OPERATIONS.md",
		"docs/WEB_UI.md",
	}
	linkRe := regexp.MustCompile(`\[[^\]]+\]\(([^)#]+)(?:#[^)]+)?\)`)
	for _, rel := range mdFiles {
		full := filepath.Join(root, filepath.FromSlash(rel))
		data, rErr := os.ReadFile(full)
		if rErr != nil {
			t.Fatalf("missing required documentation file %s: %v", rel, rErr)
		}
		for _, m := range linkRe.FindAllStringSubmatch(string(data), -1) {
			target := m[1]
			if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(full), filepath.FromSlash(target)))
			if _, stErr := os.Stat(resolved); stErr != nil {
				t.Errorf("broken markdown link in %s -> %q (resolved: %s)", rel, target, resolved)
			}
		}
	}

	ucBytes, err := os.ReadFile(filepath.Join(root, "docs", "USECASES.md"))
	if err != nil {
		t.Fatal(err)
	}
	testRefRe := regexp.MustCompile("`(Test[A-Za-z0-9_]+)`")
	cited := testRefRe.FindAllStringSubmatch(string(ucBytes), -1)
	if len(cited) < 6 {
		t.Fatalf("expected docs/USECASES.md to cite at least 6 automated Go tests, found %d", len(cited))
	}
	for _, m := range cited {
		if !realTests[m[1]] {
			t.Errorf("docs/USECASES.md cites non-existent Go test function %q", m[1])
		}
	}
}
