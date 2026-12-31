package delegate

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/port"
)

// RuntimeProviderCatalog describes a selectable LLM provider and its model catalog for a CLI runtime.
type RuntimeProviderCatalog struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	PrefixModel bool     `json:"prefix_model"`
	Models      []string `json:"models"`
}

var (
	providerCatalogMu     sync.Mutex
	providerCatalogCached map[string][]RuntimeProviderCatalog
	providerCatalogExpiry time.Time
)

const providerCatalogTTL = 20 * time.Second

// DiscoverRuntimeProviders discovers switchable providers and model catalogs across installed CLI harnesses,
// caching results briefly so `/api/seats` stays instantaneous.
func DiscoverRuntimeProviders(ctx context.Context) map[string][]RuntimeProviderCatalog {
	now := time.Now()
	providerCatalogMu.Lock()
	if providerCatalogCached != nil && now.Before(providerCatalogExpiry) {
		cloned := cloneProviderCatalogMap(providerCatalogCached)
		providerCatalogMu.Unlock()
		return cloned
	}
	providerCatalogMu.Unlock()

	computed := discoverRuntimeProvidersUncached(ctx, nil)

	providerCatalogMu.Lock()
	providerCatalogCached = cloneProviderCatalogMap(computed)
	providerCatalogExpiry = time.Now().Add(providerCatalogTTL)
	providerCatalogMu.Unlock()
	return computed
}

func cloneProviderCatalogMap(src map[string][]RuntimeProviderCatalog) map[string][]RuntimeProviderCatalog {
	out := make(map[string][]RuntimeProviderCatalog, len(src))
	for k, list := range src {
		cp := make([]RuntimeProviderCatalog, len(list))
		for i, item := range list {
			cp[i] = RuntimeProviderCatalog{
				ID:          item.ID,
				Label:       item.Label,
				PrefixModel: item.PrefixModel,
				Models:      slices.Clone(item.Models),
			}
		}
		out[k] = cp
	}
	return out
}

// Managed runtimes must not start a legacy executable or inherit its cached models.
func DiscoverUnmanagedProviders(ctx context.Context, managed map[string]port.RuntimePlugin) map[string][]RuntimeProviderCatalog {
	if len(managed) == 0 {
		return DiscoverRuntimeProviders(ctx)
	}
	return discoverRuntimeProvidersUncached(ctx, managed)
}

func discoverRuntimeProvidersUncached(ctx context.Context, managed map[string]port.RuntimePlugin) map[string][]RuntimeProviderCatalog {
	pctx, cancel := context.WithTimeout(ctx, 6000*time.Millisecond)
	defer cancel()

	var (
		wg            sync.WaitGroup
		claudeModels  []string
		codexModels   []string
		agyModels     []string
		defaultModels []string
		defaultBase   string
		openCodeCats  []RuntimeProviderCatalog
	)

	_, skipMagi := managed["magi"]
	_, skipCodex := managed["codex"]
	_, skipOpenCode := managed["opencode"]
	magiRoot := findHostMagiConfigRoot()
	defaultBase = parseTopLevelTOMLString(readHostMagiConfigTOML(), "base_url")
	claudeStore := readMagiPluginDataFile(magiRoot, "claudecode.json")
	codexStore := readMagiPluginDataFile(magiRoot, "codex.json")
	agyStore := readMagiPluginDataFile(magiRoot, "antigravity.json")

	wg.Add(5)
	go func() {
		defer wg.Done()
		claudeModels = discoverClaudeModels(pctx, claudeStore)
	}()
	go func() {
		defer wg.Done()
		if !skipCodex {
			codexModels = discoverCodexModels(pctx, codexStore)
		}
	}()
	go func() {
		defer wg.Done()
		agyModels = discoverAntigravityModels(pctx, agyStore)
	}()
	go func() {
		defer wg.Done()
		if skipMagi {
			return
		}
		if base := strings.TrimRight(strings.TrimSpace(defaultBase), "/"); base != "" {
			shimBases := map[string]bool{
				shimPortBaseURL(claudeStore): true,
				shimPortBaseURL(codexStore):  true,
				shimPortBaseURL(agyStore):    true,
			}
			if !shimBases[base] {
				defaultModels = filterValidModels(probeOpenAIModels(pctx, base))
			}
		}
	}()
	go func() {
		defer wg.Done()
		if !skipOpenCode {
			openCodeCats = discoverOpenCodeProviders(pctx)
		}
	}()
	wg.Wait()

	result := make(map[string][]RuntimeProviderCatalog)

	// 1. `magi`: multi-provider runtime (`claudecode`, `codex`, `antigravity`, `default`).
	var magiProviders []RuntimeProviderCatalog
	if len(claudeModels) > 0 {
		magiProviders = append(magiProviders, RuntimeProviderCatalog{
			ID:          "claudecode",
			Label:       "claudecode (Claude Code)",
			PrefixModel: true,
			Models:      claudeModels,
		})
	}
	if len(codexModels) > 0 {
		magiProviders = append(magiProviders, RuntimeProviderCatalog{
			ID:          "codex",
			Label:       "codex (OpenAI Codex)",
			PrefixModel: true,
			Models:      codexModels,
		})
	}
	if len(agyModels) > 0 {
		magiProviders = append(magiProviders, RuntimeProviderCatalog{
			ID:          "antigravity",
			Label:       "antigravity (Antigravity / agy)",
			PrefixModel: true,
			Models:      agyModels,
		})
	}
	if len(defaultModels) > 0 {
		lbl := "default"
		if defaultBase != "" {
			lbl = "default (" + defaultBase + ")"
		}
		magiProviders = append(magiProviders, RuntimeProviderCatalog{
			ID:          "default",
			Label:       lbl,
			PrefixModel: true,
			Models:      defaultModels,
		})
	}
	if !skipMagi && len(magiProviders) > 0 {
		result["magi"] = magiProviders
	}

	// 2. Single-provider native CLIs (`claude`, `codex`, `agy`).
	if len(claudeModels) > 0 {
		result["claude"] = []RuntimeProviderCatalog{{
			ID:          "claude",
			Label:       "Claude Code",
			PrefixModel: false,
			Models:      claudeModels,
		}}
	}
	if len(codexModels) > 0 {
		var nativeCodex []string
		for _, m := range codexModels {
			if m != "codex-default" {
				nativeCodex = append(nativeCodex, m)
			}
		}
		if len(nativeCodex) > 0 {
			result["codex"] = []RuntimeProviderCatalog{{
				ID:          "codex",
				Label:       "OpenAI Codex",
				PrefixModel: false,
				Models:      nativeCodex,
			}}
		}
	}
	if len(agyModels) > 0 {
		var nativeAgy []string
		for _, m := range agyModels {
			if m != "antigravity-default" {
				nativeAgy = append(nativeAgy, m)
			}
		}
		if len(nativeAgy) > 0 {
			result["agy"] = []RuntimeProviderCatalog{{
				ID:          "agy",
				Label:       "Antigravity",
				PrefixModel: false,
				Models:      nativeAgy,
			}}
		}
	}

	// 3. `opencode`: multi-provider `<provider>/<model>` catalog.
	if len(openCodeCats) > 0 {
		result["opencode"] = openCodeCats
	}

	return result
}

func findHostMagiConfigRoot() string {
	if ucd, err := os.UserConfigDir(); err == nil && ucd != "" {
		cand := filepath.Join(ucd, "magi")
		if st, sErr := os.Stat(cand); sErr == nil && st.IsDir() {
			return cand
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".config", "magi")
		if st, sErr := os.Stat(cand); sErr == nil && st.IsDir() {
			return cand
		}
	}
	return ""
}

type magiPluginStoreSnapshot struct {
	ShimPort       float64        `json:"shim_port"`
	ProviderBase   string         `json:"provider_base"`
	ProviderModels []string       `json:"provider_models"`
	LearnedWindows map[string]any `json:"learned_windows"`
}

func readMagiPluginDataFile(magiRoot, name string) magiPluginStoreSnapshot {
	if magiRoot == "" {
		return magiPluginStoreSnapshot{}
	}
	raw, err := os.ReadFile(filepath.Join(magiRoot, "plugin-data", name))
	if err != nil {
		return magiPluginStoreSnapshot{}
	}
	var snap magiPluginStoreSnapshot
	_ = json.Unmarshal(raw, &snap)
	return snap
}

func shimPortBaseURL(snap magiPluginStoreSnapshot) string {
	if snap.ProviderBase != "" {
		return strings.TrimRight(strings.TrimSpace(snap.ProviderBase), "/")
	}
	if snap.ShimPort > 0 && snap.ShimPort <= 65535 {
		return fmt.Sprintf("http://127.0.0.1:%d/v1", int(snap.ShimPort))
	}
	return ""
}

func probeOpenAIModels(ctx context.Context, baseURL string) []string {
	if baseURL == "" {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 850*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/models", nil)
	if err != nil {
		return nil
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.NewDecoder(resp.Body).Decode(&body) != nil {
		return nil
	}
	var out []string
	for _, m := range body.Data {
		if id := strings.TrimSpace(m.ID); id != "" {
			out = append(out, id)
		}
	}
	return out
}

func discoverClaudeModels(ctx context.Context, snap magiPluginStoreSnapshot) []string {
	if base := shimPortBaseURL(snap); base != "" {
		if live := filterValidModels(probeOpenAIModels(ctx, base)); len(live) > 0 {
			return live
		}
	}
	if _, err := exec.LookPath("claude"); err != nil {
		return nil
	}
	models := []string{"opus", "sonnet", "haiku"}
	var extra []string
	for k := range snap.LearnedWindows {
		k = strings.TrimSpace(k)
		if k != "" && !slices.Contains(models, k) {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	models = append(models, extra...)
	return filterValidModels(models)
}

func discoverCodexModels(ctx context.Context, snap magiPluginStoreSnapshot) []string {
	if base := shimPortBaseURL(snap); base != "" {
		if live := filterValidModels(probeOpenAIModels(ctx, base)); len(live) > 0 {
			return live
		}
	}
	if _, err := exec.LookPath("codex"); err != nil {
		return nil
	}
	models := []string{"codex-default"}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if m := parseTopLevelTOMLStringFromFile(filepath.Join(home, ".codex", "config.toml"), "model"); m != "" && !slices.Contains(models, m) {
			models = append(models, m)
		}
	}
	for _, m := range snap.ProviderModels {
		if !slices.Contains(models, m) {
			models = append(models, m)
		}
	}
	return filterValidModels(models)
}

func parseAntigravityModelsOutput(raw string) []string {
	var models []string
	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if _, disp, ok := strings.Cut(line, "\t"); ok && strings.TrimSpace(disp) != "" {
			models = append(models, strings.TrimSpace(disp))
		} else {
			models = append(models, line)
		}
	}
	return filterValidModels(models)
}

func fallbackAntigravityModels(snap magiPluginStoreSnapshot) []string {
	var models []string
	for _, m := range snap.ProviderModels {
		if !slices.Contains(models, m) {
			models = append(models, m)
		}
	}
	var learned []string
	for k := range snap.LearnedWindows {
		k = strings.TrimSpace(k)
		if k != "" && !slices.Contains(models, k) {
			learned = append(learned, k)
		}
	}
	sort.Strings(learned)
	models = append(models, learned...)
	models = filterValidModels(models)
	if len(models) == 0 {
		return []string{"antigravity-default"}
	}
	return models
}

func discoverAntigravityModels(ctx context.Context, snap magiPluginStoreSnapshot) []string {
	if base := shimPortBaseURL(snap); base != "" {
		if live := filterValidModels(probeOpenAIModels(ctx, base)); len(live) > 0 {
			return live
		}
	}
	agyBin, err := exec.LookPath("agy")
	if err != nil {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 5000*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(cctx, agyBin, "models").Output()
	if err == nil {
		if live := parseAntigravityModelsOutput(string(out)); len(live) > 0 {
			return live
		}
	}
	return fallbackAntigravityModels(snap)
}

func discoverOpenCodeProviders(ctx context.Context) []RuntimeProviderCatalog {
	ocBin, err := exec.LookPath("opencode")
	if err != nil {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(cctx, ocBin, "models").Output()
	if err != nil {
		return nil
	}
	var order []string
	byProv := make(map[string][]string)
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		prov, mod, ok := strings.Cut(line, "/")
		prov = strings.TrimSpace(prov)
		mod = strings.TrimSpace(mod)
		if !ok || prov == "" || mod == "" {
			continue
		}
		if ValidateModelName(prov+"/"+mod) != nil {
			continue
		}
		if _, exists := byProv[prov]; !exists {
			order = append(order, prov)
		}
		if !slices.Contains(byProv[prov], mod) {
			byProv[prov] = append(byProv[prov], mod)
		}
	}
	sort.Strings(order)
	cats := make([]RuntimeProviderCatalog, 0, len(order))
	for _, prov := range order {
		cats = append(cats, RuntimeProviderCatalog{
			ID:          prov,
			Label:       prov,
			PrefixModel: true,
			Models:      byProv[prov],
		})
	}
	return cats
}

func filterValidModels(models []string) []string {
	var out []string
	for _, m := range models {
		clean := strings.TrimSpace(m)
		if clean == "" || ValidateModelName(clean) != nil || slices.Contains(out, clean) {
			continue
		}
		out = append(out, clean)
	}
	return out
}

func parseTopLevelTOMLStringFromFile(path, wantKey string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return parseTopLevelTOMLString(string(raw), wantKey)
}

func parseTopLevelTOMLString(tomlText, wantKey string) string {
	for _, line := range strings.Split(tomlText, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			break
		}
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok || strings.TrimSpace(k) != wantKey {
			continue
		}
		v = strings.TrimSpace(v)
		if idx := strings.Index(v, " #"); idx >= 0 {
			v = strings.TrimSpace(v[:idx])
		}
		v = strings.Trim(v, `"'`)
		return strings.TrimSpace(v)
	}
	return ""
}
