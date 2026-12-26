package delegate

import (
	"strings"

	"github.com/sayaya1090/nerv/internal/port"
)

// HarnessStrategy binds CLI syntax and wire formats. Strategies are shared
// across runs. Mutable counters belong to the individual stream.
type HarnessStrategy interface {
	consultArgs(workdir, schema, model string) []string
	executeArgs(cell string, budget float64, minutes int, model string) []string
	residentArgs(argv []string, darwinSandbox bool) []string
	resumeArgs(argv []string, id string) ([]string, bool)
	parseLine(string) string
	feedUsage(*liveUsageTracker, string) (int, *port.CacheUsage, bool)
	normalize(string, bool) (string, int)
	errorMessage(string) string
	sessionID(string) string
	capabilities() harnessCapabilities
}

type nativeProtocol uint8

const (
	noRPC nativeProtocol = iota
	codexAppServer
	acpPrompt
	acpWithSteeringExtension
)

type harnessCapabilities struct {
	family, imageFlag string
	protocol          nativeProtocol
	transcriptUsage   bool
}

type baseStrategy struct {
	caps   harnessCapabilities
	output func(string, bool) (string, int)
	usage  func(*liveUsageTracker, string) (int, *port.CacheUsage, bool)
}

type codexStrategy struct{ baseStrategy }
type claudeStrategy struct{ baseStrategy }
type agyStrategy struct{ baseStrategy }
type magiStrategy struct{ baseStrategy }
type openCodeStrategy struct{ baseStrategy }

// Gemini has no standalone invocation contract here. Keep its plain output
// fallback without silently substituting an AGY command.
type geminiStrategy struct{ baseStrategy }

// Read-only after initialization. CLI names are exact for argument validation.
var harnessStrategies = map[string]HarnessStrategy{
	"codex": codexStrategy{baseStrategy{
		caps:   harnessCapabilities{family: "openai-gpt", imageFlag: "--image", protocol: codexAppServer},
		output: NormalizeCodexOutput, usage: (*liveUsageTracker).feedCodex,
	}},
	"claude": claudeStrategy{baseStrategy{
		caps:   harnessCapabilities{family: "anthropic-claude"},
		output: NormalizeClaudeOutput, usage: (*liveUsageTracker).feedClaude,
	}},
	"agy": agyStrategy{baseStrategy{
		caps:   harnessCapabilities{family: "google-gemini", transcriptUsage: true, protocol: acpPrompt},
		output: NormalizeAgyOutput,
	}},
	"magi": magiStrategy{baseStrategy{
		caps:   harnessCapabilities{family: "magi-council"},
		output: NormalizeMagiOutput, usage: (*liveUsageTracker).feedMagi,
	}},
	"opencode": openCodeStrategy{baseStrategy{
		caps:   harnessCapabilities{family: "opencode-multi", imageFlag: "--file", protocol: acpWithSteeringExtension},
		output: NormalizeOpenCodeOutput, usage: (*liveUsageTracker).feedOpenCode,
	}},
	"gemini": geminiStrategy{baseStrategy{caps: harnessCapabilities{family: "unknown"}}},
}

func strategyFor(name string) HarnessStrategy {
	if s, ok := harnessStrategies[name]; ok {
		return s
	}
	return baseStrategy{caps: harnessCapabilities{family: "unknown"}}
}

func (s baseStrategy) capabilities() harnessCapabilities                 { return s.caps }
func (baseStrategy) consultArgs(string, string, string) []string         { return nil }
func (baseStrategy) executeArgs(string, float64, int, string) []string   { return nil }
func (baseStrategy) resumeArgs(argv []string, _ string) ([]string, bool) { return argv, false }
func (baseStrategy) sessionID(string) string                             { return "" }
func (baseStrategy) errorMessage(string) string                          { return "" }

// Mixed streams (including nested council tools) use the same envelope
// precedence regardless of the outer CLI.
func (baseStrategy) parseLine(raw string) string { return normalizeAgentStreamLine(raw) }
func (s baseStrategy) feedUsage(t *liveUsageTracker, line string) (int, *port.CacheUsage, bool) {
	if s.usage == nil {
		return 0, nil, false
	}
	return s.usage(t, line)
}
func (s baseStrategy) normalize(raw string, stripCodeFence bool) (string, int) {
	if s.output != nil {
		return s.output(raw, stripCodeFence)
	}
	text := strings.TrimSpace(raw)
	if stripCodeFence {
		text = unwrapMarkdownFence(text)
	}
	return text, 0
}
