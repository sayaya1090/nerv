package docs

import "embed"

// FS embeds NERV's Markdown development documentation as the single source of
// truth for runtime agent guidance (nerv_system_guide MCP tool).
//
//go:embed *.md
var FS embed.FS
