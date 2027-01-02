package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestScope(t *testing.T) {
	const input = `{"contract_version":1,"id":"ext-github","version":"1.0.0","operation":"read","workspace":{"id":"one"},"grants":["workspace.read","source.configuration.read"],"payload":{"schema_version":1,"interface":"SourceControl","major":1,"operation":"pr.read"}}`
	for _, payload := range []string{
		`"configuration.read","provider":"other","repositories":[]`,
		`"configuration.read","provider":"github","repositories":null`,
	} {
		var b bytes.Buffer
		if serve(strings.NewReader(strings.Replace(input, `"pr.read"`, payload, 1)), &b) == nil || b.Len() != 0 {
			t.Fatal(payload)
		}
	}
	for _, pair := range [][2]string{{"source.configuration.read", "case.read"}, {"workspace.read", "case.read"}, {"ext-github", "ext-other"}, {"pr.read", "pr.merge"}, {"pr.read", "issue.comment"}, {"pr.read", "ci.dispatch"}, {"SourceControl", "Other"}, {`"major":1`, `"major":2`}, {"1.0.0", "2.0.0"}, {"one", ""}, {`"read"`, `"command"`}} {
		var b bytes.Buffer
		if serve(strings.NewReader(strings.Replace(input, pair[0], pair[1], 1)), &b) == nil || b.Len() != 0 {
			t.Fatal(pair)
		}
	}
}

func TestConfigurationBounds(t *testing.T) {
	const prefix = `{"contract_version":1,"id":"ext-github","version":"1.0.0","operation":"read","workspace":{"id":"one"},"grants":["workspace.read","source.configuration.read"],"payload":{"schema_version":1,"interface":"SourceControl","major":1,"operation":"configuration.read","provider":"github","repositories":[`
	const limit = 256 << 10
	check := func(name, input string, wantOK bool) int {
		t.Helper()
		var b bytes.Buffer
		err := serve(strings.NewReader(input), &b)
		if (err == nil) != wantOK || (!wantOK && b.Len() != 0) || (wantOK && (b.Len() == 0 || b.Len() > limit)) {
			t.Errorf("%s: input=%d output=%d err=%v", name, len(input), b.Len(), err)
		}
		return b.Len()
	}
	valid := prefix + `"org/repo"]}}`
	check("workspace", strings.Replace(valid, "one", "   ", 1), false)
	check("invalid UTF-8", strings.Replace(valid, "one", "\xff", 1), false)
	padded := valid + strings.Repeat(" ", limit-len(valid))
	check("input limit", padded, true)
	check("input overflow", padded+" ", false)
	for _, slug := range []string{"", "org", "org/", "../repo", "org/a/b", "org/repo?token=value", "org/" + strings.Repeat("a", 101)} {
		check("invalid slug", prefix+`"org/ok","`+slug+`"]}}`, false)
	}
	// A list of short names expands into a larger array of full_name objects.
	base := check("minimum", prefix+`"a/b"]}}`, true)
	const entry = `,{"full_name":"a/b"}`
	n := (limit - base) / len(entry)
	padding := (limit - base) % len(entry)
	list := prefix + strings.Repeat(`"a/b",`, n) + `"a/b` + strings.Repeat("x", padding)
	if got := check("output limit", list+`"]}}`, true); got != limit {
		t.Errorf("output size %d", got)
	}
	check("output overflow", list+`x"]}}`, false)
}
