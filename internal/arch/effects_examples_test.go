package arch_test

import (
	"go/importer"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"
)

func TestLayerEffectExamples(t *testing.T) {
	std := importer.Default()
	for _, tc := range []struct {
		path, code string
		want       []string
	}{
		{"core/domain/io_windows.go", `import (disk "os"; p "path/filepath"; clock "time")
func check(s string){ disk.Stat(s); p.EvalSymlinks(s); _ = clock.Now() }`, []string{"os.Stat", "path/filepath.EvalSymlinks", "time.Now"}},
		{"core/domain/read_linux.go", `import (. "os"; "io/fs"; . "time")
func check(f fs.FS){ ReadFile("x"); fs.ReadDir(f,"."); (Now)() }`, []string{"os.ReadFile", "io/fs.ReadDir", "time.Now"}},
		{"core/domain/path.go", `import ("path/filepath"; "os"; "time")
func check(s string, time interface{Now()}){ time.Now(); filepath.Clean(filepath.Join(s,"x")); os.IsNotExist(nil) }
var _ = time.Second`, nil},
		{"app/nested/run_windows.go", `import launch "os/exec"
func start(c *launch.Cmd){ launch.Command("x"); c.Start() }`, []string{"os/exec.Command", "os/exec.Start"}},
		{"app/run.go", `import . "os/exec"
var launch = CommandContext
func run(){ (&Cmd{Path:"x"}).Run() }`, []string{"os/exec.CommandContext", "os/exec.Run"}},
		{"app/doctor.go", `import "os/exec"
func check(){ exec.LookPath("x"); exec:=struct{Command func(string)}{}; exec.Command("x") }`, nil},
		{"app/run_test.go", `import "os/exec"
var run = exec.Command`, nil},
		{"adapter/local/run.go", `import "os/exec"
var run = exec.Command`, nil},
	} {
		t.Run(tc.path, func(t *testing.T) {
			path := "internal/" + tc.path
			found := scanEffects(t, std, path, []byte("package example\n"+tc.code))
			var got []string
			for _, f := range found {
				got = append(got, f.symbol)
				if !strings.HasPrefix(f.String(), path+":") || f.line < 3 || f.expression == "" || f.fix == "" {
					t.Errorf("incomplete diagnostic: %s", f)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestOptionalFeatureDependencies(t *testing.T) {
	for pkg, want := range map[string]bool{
		"internal/core/plugins/contract":                  true,
		"internal/core/features/contracts":                true,
		"internal/core/capability":                        true,
		"internal/adapter/features":                       false,
		"internal/core/delivery":                          true,
		"internal/core/plugins/example":                   false,
		"internal/core/features/contracts/implementation": false,
		"internal/plugins/example":                        false,
		"internal/adapter/optional/example":               false,
	} {
		src := "package example\nimport _ " + "`" + modulePrefix + pkg + "`"
		file, err := parser.ParseFile(token.NewFileSet(), "example.go", src, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		if coreImportAllowed(importPath(t, file.Imports[0])) != want {
			t.Errorf("Core import %s: want allowed=%t", pkg, want)
		}
	}
}

func TestEffectExceptionDrift(t *testing.T) {
	f := finding{effect{"internal/app/run.go", "start", `exec.Command("fixed")`}, 12, "os/exec.Command", processAdvice}
	allow := func() map[effect]string { return map[effect]string{f.effect: "fixture only"} }
	if msgs := checkEffects([]finding{f, f}, allow()); len(msgs) != 1 || !strings.Contains(msgs[0], `run.go:12: exec.Command("fixed")`) || !strings.Contains(msgs[0], processAdvice) {
		t.Fatalf("duplicate: %v", msgs)
	}
	f.expression = `exec.Command("different")`
	old := effect{f.file, f.function, `exec.Command("fixed")`}
	if msgs := checkEffects([]finding{f}, map[effect]string{old: "fixture only"}); len(msgs) != 2 || !strings.Contains(msgs[1], "unused exception") {
		t.Fatalf("replacement: %v", msgs)
	}
	for e := range reviewedCalls(false) {
		if strings.Contains(e.file, "harness_sessions") {
			t.Fatal("session exception active after #1218")
		}
	}
}
