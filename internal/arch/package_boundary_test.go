package arch_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const bundleRoot = "clients/web/ui/packages/"
const shellRoot = "clients/web/ui/shell-ui/src/main/webapp/"

var legacyAsset = regexp.MustCompile(`^/packages/(agents|cases|cost|hub|inbox|releases|seats|projects|settings|onboarding)/$`)
var relativeImport = regexp.MustCompile(`["'](?:\.\./)+([a-z][a-z0-9_-]*)/`)
var packageRefs = regexp.MustCompile(`(?:pkg\.|/plugins/|/api/packages/|/packages/)([a-z][a-z0-9_-]*)[./'"]`)

// Built-in feature policy subpackages and self-contained adapters are siblings.
// Only the composition root may import more than one.
func owner(path string) string {
	for _, base := range []string{"internal/adapter/features/", "internal/adapter/packages/", "internal/adapter/plugins/", shellRoot + "packages/", bundleRoot} {
		if rest, ok := strings.CutPrefix(path, base); ok {
			id, _, _ := strings.Cut(rest, "/")
			if !strings.Contains(id, ".") {
				return id
			}
		}
	}
	if path == "internal/adapter/documentapproval" || strings.HasPrefix(path, "internal/adapter/documentapproval/") {
		return "document-approval"
	}
	return ""
}

func violations(path string, src []byte) ([]string, error) {
	from := owner(path)
	common := strings.HasPrefix(path, "internal/core/") || strings.HasPrefix(path, "internal/app/") ||
		strings.HasPrefix(path, "internal/adapter/web/") || strings.HasPrefix(path, "internal/port/") ||
		strings.HasPrefix(path, "cmd/nerv-web/") || strings.HasPrefix(path, "cmd/nerv/")
	shell := strings.HasPrefix(path, shellRoot+"js/")
	if path == "cmd/nerv-web/catalog_document.go" || path == "cmd/nerv-web/catalog_builtin.go" || path == "cmd/nerv/catalog_builtin.go" || (!common && !shell && from == "") {
		return nil, nil
	}
	var bad []string
	if strings.HasSuffix(path, ".go") {
		f, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
		if err != nil {
			return nil, err
		}
		for _, imp := range f.Imports {
			dep, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return nil, err
			}
			rel := strings.TrimPrefix(dep, modulePrefix)
			if to := owner(rel); to != "" && to != from || rel == "internal/adapter/features" || rel == strings.TrimSuffix(bundleRoot, "/") {
				bad = append(bad, dep)
			}
		}
		if common {
			ast.Inspect(f, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING && (strings.Contains(lit.Value, "document-approval") || packageRefs.MatchString(lit.Value)) {
					bad = append(bad, lit.Value)
				}
				return true
			})
		}
	} else if strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".mjs") || strings.HasSuffix(path, ".css") {
		for _, m := range packageRefs.FindAllStringSubmatch(string(src), -1) {
			// The static asset manifest owns legacy split bundles. It cannot refer to an authenticated package.
			if m[1] != from && !(shell && legacyAsset.MatchString(m[0]) && strings.HasSuffix(path, "/01b-ui-extension-registry.js")) {
				bad = append(bad, m[0])
			}
		}
		if from != "" {
			for _, m := range relativeImport.FindAllStringSubmatch(string(src), -1) {
				if m[1] != from {
					bad = append(bad, m[0])
				}
			}
		}
		if shell && strings.Contains(string(src), "document-approval") {
			bad = append(bad, "document-approval")
		}
	}
	return bad, nil
}

func TestPackageBoundaries(t *testing.T) {
	for _, tc := range []struct{ path, source string }{
		{bundleRoot + "repo/bundle.mjs", "import '../connector/bundle.mjs'"},
		{"internal/adapter/web/bad.go", "package web\nimport _ \"" + modulePrefix + "clients/web/ui/packages\""},
		{"internal/app/bad.go", "package app\nimport _ \"" + modulePrefix + "internal/adapter/features\""},
		{"internal/adapter/web/bad.go", `package web; const path = "/api/packages/audit/read"`},
		{"cmd/nerv-web/main.go", `package main; const flag = "document-approval-workspaces"`},
		{"cmd/nerv/cmd_release.go", "package main\nimport _ \"" + modulePrefix + "internal/adapter/features\""},
		{"internal/core/capability/bad.go", "package capability\nimport _ \"" + modulePrefix + "internal/adapter/documentapproval\""},
		{"internal/adapter/features/stages/bad.go", "package stages\nimport _ \"" + modulePrefix + "internal/adapter/features/connector\""},
		{shellRoot + "js/bad.js", "if (id === 'document-approval') open()"},
		{shellRoot + "packages/a/bundle.js", "import '/packages/b/bundle.js'"},
		{shellRoot + "packages/a/bundle.js", "import '../b/bundle.js'"},
	} {
		if bad, err := violations(tc.path, []byte(tc.source)); err != nil || len(bad) == 0 {
			t.Fatalf("missed violation in %s: %v", tc.path, err)
		}
	}
	root := "../.."
	for _, dir := range []string{"internal/core", "internal/app", "internal/port", "internal/adapter", "cmd/nerv", "cmd/nerv-web", shellRoot, bundleRoot} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if d.IsDir() || strings.HasSuffix(path, "_test.go") || (!strings.HasSuffix(rel, ".go") && owner(rel) == "" && !strings.HasPrefix(rel, shellRoot+"js/")) {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			bad, err := violations(rel, data)
			if len(bad) > 0 {
				t.Errorf("%s directly references %v", rel, bad)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
