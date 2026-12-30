package arch_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/core/ledger"
)

const modulePrefix = "github.com/sayaya1090/nerv/"

func importPath(t *testing.T, imp *ast.ImportSpec) string {
	t.Helper()
	pkg, err := strconv.Unquote(imp.Path.Value)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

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
			pkg := importPath(t, imp)
			switch {
			case strings.HasPrefix(pkg, modulePrefix+"internal/adapter/features/"):
				owner := strings.TrimPrefix(pkg, modulePrefix+"internal/adapter/features/")
				if owner == "repository" {
					owner = "repo"
				}
				if rel != "internal/adapter/features/assemble_"+owner+".go" {
					t.Errorf("%s imports a feature implementation %q outside host assembly", rel, pkg)
				}
			case pkg == modulePrefix+"internal/adapter/features":
				t.Errorf("%s imports builtin providers; assemble them in the host and inject the registry", rel)
			case strings.HasPrefix(rel, "internal/core/"):
				if !coreImportAllowed(pkg) {
					t.Errorf("layer violation: %s:%d imports %q; depend on a Core contract and wire implementations outside Core", rel, fset.PositionFor(imp.Pos(), false).Line, pkg)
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

	reRow := regexp.MustCompile("(?m)^\\|[^|]*\\|\\s*`([a-z]+(?:\\.[a-z_]+)+)`\\s*\\|")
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
		"docs/SCENARIOS.md",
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

// TestSurfaceRegistryCompletenessAndAuthInvariants validates the single-source-of-truth HTTP
// RouteSpec registry (`web.HTTPRouteSpecs()`), ensures no raw `HandleFunc("<literal>", ...)`
// registrations bypass `route_registry.go`, and audits `cmd/nerv/main.go` CLI subcommands.
func TestSurfaceRegistryCompletenessAndAuthInvariants(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", ".."))
	fset := token.NewFileSet()

	// 1. Validate every RouteSpec in the single-source-of-truth HTTP route table.
	specs := web.HTTPRouteSpecs()
	if len(specs) < 90 {
		t.Fatalf("HTTP route registry self-check failed: expected >= 90 routes, got %d", len(specs))
	}
	seenPatterns := make(map[string]bool, len(specs))
	for _, spec := range specs {
		route := spec.Pattern()
		if seenPatterns[route] {
			t.Fatalf("duplicate HTTP route spec %q", route)
		}
		seenPatterns[route] = true
		if !spec.ZoneScope.Valid() {
			t.Fatalf("surface security violation: route %q has invalid ZoneScope %q", route, spec.ZoneScope)
		}
		if !spec.WorkspaceScope.Valid() {
			t.Fatalf("surface security violation: route %q has invalid WorkspaceScope %q", route, spec.WorkspaceScope)
		}
		if strings.Contains(spec.Path, "/api/") && !spec.AuthRequired {
			t.Fatalf("surface security violation: API route %q declared with AuthRequired=false", route)
		}
		if spec.Method != "" {
			verbMutates := spec.Method == "POST" || spec.Method == "PUT" || spec.Method == "DELETE" || spec.Method == "PATCH"
			if spec.Mutates != verbMutates {
				t.Fatalf("surface mutability mismatch on %q: verb=%s vs Mutates=%v", route, spec.Method, spec.Mutates)
			}
		}
	}

	// 2. AST scan of all internal/adapter/web/*.go files to ensure NO raw string-literal
	// `HandleFunc("<pattern>", ...)` bypasses the single RouteSpec table.
	webFiles, err := filepath.Glob(filepath.Join(root, "internal", "adapter", "web", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	tableRegistrationCalls := 0
	for _, webPath := range webFiles {
		if strings.HasSuffix(webPath, "_test.go") {
			continue
		}
		webFile, err := parser.ParseFile(fset, webPath, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(webFile, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "HandleFunc" {
				return true
			}
			if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				pattern := strings.Trim(lit.Value, `"`)
				t.Errorf("raw HandleFunc(%q) in %s bypasses RouteSpec registry — declare it in internal/adapter/web/route_registry.go instead", pattern, filepath.Base(webPath))
				return true
			}
			tableRegistrationCalls++
			return true
		})
	}
	if tableRegistrationCalls == 0 {
		t.Fatalf("AST route scanner self-check failed: expected table-driven mux.HandleFunc registration in server_routes.go")
	}

	// 3. AST scan of cmd/nerv/main.go top-level `switch args[0]` CLI subcommands.
	cliFile, err := parser.ParseFile(fset, filepath.Join(root, "cmd", "nerv", "main.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	foundCmds := 0
	ast.Inspect(cliFile, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "run" {
			return true
		}
		ast.Inspect(fn.Body, func(sn ast.Node) bool {
			cc, ok := sn.(*ast.CaseClause)
			if !ok {
				return true
			}
			for _, expr := range cc.List {
				if lit, ok := expr.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					cmdName := strings.Trim(lit.Value, `"`)
					foundCmds++
					if _, declared := RegisteredCLISubcommands[cmdName]; !declared {
						t.Errorf("unregistered CLI subcommand %q in cmd/nerv/main.go — must be declared in RegisteredCLISubcommands", cmdName)
					}
				}
			}
			return true
		})
		return false
	})
	if foundCmds < 15 {
		t.Fatalf("AST CLI scanner self-check failed: found only %d subcommands", foundCmds)
	}

	// 4. Verify CLI `Mutates: false` declarations never invoke state-mutating Service/Store methods!
	funcByName := make(map[string]*ast.FuncDecl)
	for _, decl := range cliFile.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			funcByName[fn.Name.Name] = fn
		}
	}
	mutatingSelectors := map[string]bool{
		"Publish": true, "AppendGlobal": true, "AppendCase": true, "OpenCase": true, "OpenCaseWithExternalRef": true, "OpenCaseWithOptions": true,
		"ProvisionSeat": true, "RetireSeat": true, "SwitchSeatRouting": true, "RecordDelegateStatus": true,
		"RecordFeedback": true, "OpenIssue": true, "PlanRelease": true, "UpdateReleaseMilestone": true,
		"RequestDeployApproval": true, "RequestDeployApprovalWithCandidate": true, "RequestMilestoneWaive": true, "DeployRelease": true, "RollbackRelease": true,
		"PullExternalConnector": true, "PushExternalGovernanceStatus": true, "HandleExternalWebhook": true, "HandleExternalCaseWebhook": true, "IngestExternalItems": true,
		"TriggerDreamConsolidation": true, "RunDreamConsolidation": true, "TriageStaleArtifacts": true, "PropagateUpstreamArtifactSupersede": true,
		"RequestDeclassification": true, "ResolveDecision": true, "ResolveDecisionVerified": true, "ResolveDecisionVerifiedWithOverride": true,
		"RequestPactRatification": true, "RatifyPact": true, "RatifyPactWithDecision": true,
		"InvestigateCase": true, "ExecutePact": true,
		"AttachVaultDoc": true, "AttachVaultDocCLI": true, "AttachConfluenceDoc": true,
		"ExportCaseRetrospective": true, "ExportCaseRetrospectiveCLI": true,
		"PublishCaseReportToConfluence": true, "PublishReleaseNotes": true,
		"RetryCaseLearning": true, "WriteFile": true,
	}
	ast.Inspect(funcByName["run"].Body, func(sn ast.Node) bool {
		cc, ok := sn.(*ast.CaseClause)
		if !ok {
			return true
		}
		var names []string
		for _, expr := range cc.List {
			if lit, ok := expr.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				names = append(names, strings.Trim(lit.Value, `"`))
			}
		}
		// Only inspect direct non-aliased dispatch (`cmdFoo(...)` without fixed read-only `"list"` arg).
		ast.Inspect(&ast.BlockStmt{List: cc.Body}, func(bn ast.Node) bool {
			call, ok := bn.(*ast.CallExpr)
			if !ok {
				return true
			}
			ident, ok := call.Fun.(*ast.Ident)
			if !ok || !strings.HasPrefix(ident.Name, "cmd") {
				return true
			}
			// Skip alias dispatches like `cmdIssue(dataDir, []string{"list"})` that hardcode "list".
			for _, arg := range call.Args {
				if comp, isComp := arg.(*ast.CompositeLit); isComp {
					for _, elt := range comp.Elts {
						if lit, isLit := elt.(*ast.BasicLit); isLit && strings.Trim(lit.Value, `"`) == "list" {
							return false
						}
					}
				}
			}
			targetFn := funcByName[ident.Name]
			if targetFn == nil {
				return true
			}
			for _, cmdName := range names {
				spec, exists := RegisteredCLISubcommands[cmdName]
				if !exists || spec.Mutates {
					continue
				}
				ast.Inspect(targetFn.Body, func(fnNode ast.Node) bool {
					mc, ok := fnNode.(*ast.CallExpr)
					if !ok {
						return true
					}
					if sel, ok := mc.Fun.(*ast.SelectorExpr); ok && mutatingSelectors[sel.Sel.Name] {
						t.Errorf("CLI subcommand %q is declared Mutates=false in RegisteredCLISubcommands, but %s calls mutating method %q", cmdName, ident.Name, sel.Sel.Name)
					}
					return true
				})
			}
			return true
		})
		return true
	})
}

// TestWebVendorBundleChecksumLock verifies that ALL vendored frontend assets under `vendor/` match their pinned
// version and SHA-256 digest in `clients/web/ui/VENDOR_LOCK.json`, with zero unlocked vendor files on disk.
func TestWebVendorBundleChecksumLock(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", ".."))
	uiRoot := filepath.Join(root, "clients", "web", "ui")
	lockBytes, err := os.ReadFile(filepath.Join(uiRoot, "VENDOR_LOCK.json"))
	if err != nil {
		t.Fatalf("missing clients/web/ui/VENDOR_LOCK.json: %v", err)
	}
	var lock struct {
		Bundles []struct {
			Path    string `json:"path"`
			Version string `json:"version"`
			SHA256  string `json:"sha256"`
		} `json:"bundles"`
	}
	if err := json.Unmarshal(lockBytes, &lock); err != nil || len(lock.Bundles) == 0 {
		t.Fatalf("invalid VENDOR_LOCK.json: %v", err)
	}
	lockedPaths := make(map[string]bool, len(lock.Bundles))
	for _, b := range lock.Bundles {
		if strings.TrimSpace(b.Version) == "" || len(b.SHA256) != 64 {
			t.Fatalf("incomplete vendor lock entry: %+v", b)
		}
		lockedPaths[b.Path] = true
		data, err := os.ReadFile(filepath.Join(uiRoot, filepath.FromSlash(b.Path)))
		if err != nil {
			t.Fatalf("read vendored bundle %s: %v", b.Path, err)
		}
		sum := sha256.Sum256(data)
		got := hex.EncodeToString(sum[:])
		if got != b.SHA256 {
			t.Fatalf("vendored bundle %s sha256 mismatch: got %s, want %s", b.Path, got, b.SHA256)
		}
	}
	vendorDir := filepath.Join(uiRoot, "shell-ui", "src", "main", "webapp", "vendor")
	if wErr := filepath.WalkDir(vendorDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return err
		}
		rel, rErr := filepath.Rel(uiRoot, path)
		if rErr != nil {
			return rErr
		}
		rel = filepath.ToSlash(rel)
		if !lockedPaths[rel] {
			t.Errorf("unpinned vendor asset %q missing from clients/web/ui/VENDOR_LOCK.json", rel)
		}
		return nil
	}); wErr != nil {
		t.Fatalf("walk vendor directory: %v", wErr)
	}
}

// TestHubDocManifestIntegrity enforces that docs/hub-manifest.json stays in 1:1 sync with
// docs/*.md files on disk, has valid non-cyclic derived_from references, and contains no duplicates.
func TestHubDocManifestIntegrity(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", ".."))
	manifestPath := filepath.Join(root, "docs", "hub-manifest.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read docs/hub-manifest.json: %v", err)
	}
	var manifest struct {
		Version int `json:"version"`
		Entries []struct {
			Path        string   `json:"path"`
			ArtifactURI string   `json:"artifact_uri"`
			Title       string   `json:"title"`
			DerivedFrom []string `json:"derived_from"`
		} `json:"entries"`
		Ignore []string `json:"ignore"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse docs/hub-manifest.json: %v", err)
	}
	if len(manifest.Entries) == 0 {
		t.Fatal("docs/hub-manifest.json must declare at least one entry")
	}

	knownPaths := make(map[string]bool, len(manifest.Entries))
	knownURIs := make(map[string]bool, len(manifest.Entries))
	depsByURI := make(map[string][]string, len(manifest.Entries))
	for i, e := range manifest.Entries {
		p := filepath.ToSlash(filepath.Clean(strings.TrimSpace(e.Path)))
		uri := strings.TrimSpace(e.ArtifactURI)
		if p == "" || uri == "" {
			t.Fatalf("entry[%d] has empty path or artifact_uri: %+v", i, e)
		}
		if knownPaths[p] {
			t.Errorf("duplicate path in docs/hub-manifest.json: %s", p)
		}
		if knownURIs[uri] {
			t.Errorf("duplicate artifact_uri in docs/hub-manifest.json: %s", uri)
		}
		knownPaths[p] = true
		knownURIs[uri] = true
		depsByURI[uri] = e.DerivedFrom

		diskPath := filepath.Join(root, filepath.FromSlash(p))
		if info, statErr := os.Stat(diskPath); statErr != nil || info.IsDir() {
			t.Errorf("manifest entry %s points to missing file %s", uri, p)
		}
	}

	ignoredPaths := make(map[string]bool, len(manifest.Ignore))
	for _, ig := range manifest.Ignore {
		ignoredPaths[filepath.ToSlash(filepath.Clean(strings.TrimSpace(ig)))] = true
	}

	// Every top-level docs/*.md must be registered in entries or explicitly listed in ignore.
	docEntries, err := os.ReadDir(filepath.Join(root, "docs"))
	if err != nil {
		t.Fatalf("read docs dir: %v", err)
	}
	for _, d := range docEntries {
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".md") {
			continue
		}
		rel := "docs/" + d.Name()
		if !knownPaths[rel] && !ignoredPaths[rel] {
			t.Errorf("unregistered documentation file %q: add it to docs/hub-manifest.json entries or ignore", rel)
		}
	}

	// Verify all derived_from references resolve within manifest and contain no cycles.
	for uri, deps := range depsByURI {
		for _, dep := range deps {
			clean := strings.TrimSpace(dep)
			if !knownURIs[clean] {
				t.Errorf("manifest entry %q derived_from references unknown artifact_uri %q", uri, clean)
			}
		}
	}
	state := make(map[string]int, len(depsByURI)) // 0=unvisited, 1=visiting, 2=done
	var checkCycle func(uri string, stack []string)
	checkCycle = func(uri string, stack []string) {
		if state[uri] == 2 {
			return
		}
		if state[uri] == 1 {
			t.Errorf("cycle detected in docs/hub-manifest.json derived_from: %s -> %s", strings.Join(stack, " -> "), uri)
			return
		}
		state[uri] = 1
		for _, dep := range depsByURI[uri] {
			if knownURIs[dep] {
				checkCycle(dep, append(stack, uri))
			}
		}
		state[uri] = 2
	}
	for uri := range depsByURI {
		checkCycle(uri, nil)
	}
}
