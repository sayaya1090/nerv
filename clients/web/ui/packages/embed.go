// Package bundles embeds the same reviewed ES modules as the shell build.
package bundles

import _ "embed"

//go:embed repo/bundle.mjs
var Repository string

//go:embed connector/bundle.mjs
var Connector string

//go:embed stages/bundle.mjs
var Stages string

//go:embed releases/bundle.mjs
var Releases string
