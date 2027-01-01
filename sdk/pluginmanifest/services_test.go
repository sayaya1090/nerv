package pluginmanifest

import (
	"strings"
	"testing"
)

func TestServiceDeclaration(t *testing.T) {
	good := `{"version":1,"transport":"wasi-json","requires":[{"name":"SourceControl","min":1,"max":2,"operations":["pr.read"]}]}`
	if _, e := parseServices([]byte(good)); e != nil {
		t.Fatal(e)
	}
	for _, p := range [][2]string{{"min", "Min"}, {`"min":1`, `"min":1,"min":2`}, {`"min":1`, `"min":3`}, {"version", "token"}, {"pr.read", "*"}, {`"pr.read"`, `"pr.read","pr.read"`}, {"SourceControl", "ext-github"}, {`"version":1`, `"version":2`}} {
		bad := strings.Replace(good, p[0], p[1], 1)
		if _, e := parseServices([]byte(bad)); e == nil {
			t.Fatal(bad)
		}
	}
}
