package port

import (
	"github.com/sayaya1090/nerv/internal/core/zone"
	"testing"
)

func TestPackageNamespaceIsolation(t *testing.T) {
	keys := map[string]bool{}
	for _, n := range []PackageNamespace{
		{FeatureScope{"a", zone.Secure, "one"}, "audit", "first"},
		{FeatureScope{"b", zone.Secure, "one"}, "audit", "first"},
		{FeatureScope{"a", zone.Open, "one"}, "audit", "first"},
		{FeatureScope{"a", zone.Secure, "two"}, "audit", "first"},
		{FeatureScope{"a", zone.Secure, "one"}, "report", "first"},
		{FeatureScope{"a", zone.Secure, "one"}, "audit", "second"},
		{FeatureScope{"a", zone.Secure, ""}, "audit", "first"},
	} {
		for _, k := range []string{n.SettingsKey(), n.SecretKey(), n.DataKey()} {
			if keys[k] {
				t.Fatal("namespace collision")
			}
			keys[k] = true
		}
	}
}
