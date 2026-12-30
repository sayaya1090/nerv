package port

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
)

// PackageNamespace is bound by dispatch, including for a provider without a
// workspace (node execution). No store or raw credential crosses the port.
type PackageNamespace struct {
	FeatureScope
	Feature  string
	Provider string
}

type namespaceKey struct{}

func WithPackageNamespace(ctx context.Context, scope FeatureScope, id, provider string) context.Context {
	return context.WithValue(ctx, namespaceKey{}, PackageNamespace{scope, id, provider})
}

func PackageNamespaceFrom(ctx context.Context) (PackageNamespace, bool) {
	ns, ok := ctx.Value(namespaceKey{}).(PackageNamespace)
	return ns, ok && ctx.Err() == nil
}

// Separate opaque lookup keys for provider settings, secret references and
// data. Possession of a key does not grant access to a backing store.
func (n PackageNamespace) key(kind string) string {
	value, _ := json.Marshal(n)
	return fmt.Sprintf("package/%s/%x", kind, sha256.Sum256(value))
}
func (n PackageNamespace) SettingsKey() string { return n.key("settings") }
func (n PackageNamespace) SecretKey() string   { return n.key("secret") }
func (n PackageNamespace) DataKey() string     { return n.key("data") }
