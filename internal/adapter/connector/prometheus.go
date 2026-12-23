package connector

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var _ port.MetricsQuerier = (*PrometheusConnector)(nil)

// PrometheusConnector executes operator-allowlisted canary PromQL metric queries (`CanaryMetricsProvider`)
// and bounded read-only PromQL queries (`MetricsQuerier`) for workspace-scoped companion diagnostics.
type PrometheusConnector struct {
	prof   config.IntegrationProfile
	client *http.Client
}

const (
	maxCanaryWindow            = 24 * time.Hour
	maxPromMCPSeries           = 50
	maxPromMCPSamplesPerSeries = 200
)

// NewPrometheusConnector validates `api_base_url` against SSRF and zone rules and constructs a read-only PrometheusConnector.
func NewPrometheusConnector(prof config.IntegrationProfile, allowLoopbackForTest bool) (*PrometheusConnector, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(prof.APIBaseURL), "/")
	if baseURL == "" {
		return nil, fmt.Errorf("prometheus integration %q requires api_base_url (e.g. \"http://prometheus.corp.internal:9090\")", prof.Name)
	}
	if err := ValidateExternalTargetURL(baseURL, prof.Zone, allowLoopbackForTest); err != nil {
		return nil, err
	}
	if win := strings.TrimSpace(prof.CanaryWindow); win != "" {
		d, err := time.ParseDuration(win)
		if err != nil || d <= 0 || d > maxCanaryWindow {
			return nil, fmt.Errorf("prometheus integration %q canary_window %q must be > 0 and <= 24h", prof.Name, win)
		}
	}
	for mKey, mSpec := range prof.Metrics {
		if strings.TrimSpace(mSpec.Query) == "" {
			return nil, fmt.Errorf("prometheus integration %q metric %q requires a non-empty PromQL query", prof.Name, mKey)
		}
	}
	prof.APIBaseURL = baseURL
	return &PrometheusConnector{
		prof:   prof,
		client: newSafeHTTPClient(prof.Zone, allowLoopbackForTest),
	}, nil
}

func (p *PrometheusConnector) Name() string           { return p.prof.Name }
func (p *PrometheusConnector) Provider() string       { return "prometheus" }
func (p *PrometheusConnector) Target() string         { return RedactedOrigin(p.prof.APIBaseURL) }
func (p *PrometheusConnector) Zone() zone.Zone        { return p.prof.Zone }
func (p *PrometheusConnector) EndpointOrigin() string { return RedactedOrigin(p.prof.APIBaseURL) }
func (p *PrometheusConnector) AllowsPublicPush() bool { return p.prof.AllowOutboundPush }
func (p *PrometheusConnector) DefaultWindow() string {
	return firstNonEmpty(p.prof.CanaryWindow, "15m")
}

func (p *PrometheusConnector) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}

func (p *PrometheusConnector) VerifyAndParseWebhook(map[string]string, []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, port.ErrInvalidWebhookSignature
}

func (p *PrometheusConnector) PushGovernanceStatus(context.Context, port.ExternalStatusPush) error {
	return fmt.Errorf("prometheus connector %q is read-only", p.prof.Name)
}

// FetchCanaryMetrics evaluates each operator-configured metric at `beforeTS = deployedAt` and `afterTS = min(now, deployedAt + window)`.
func (p *PrometheusConnector) FetchCanaryMetrics(ctx context.Context, releaseID, deployedAt, windowOverride string) (delivery.ReleaseCanaryReport, error) {
	if over := strings.TrimSpace(windowOverride); over != "" {
		d, err := time.ParseDuration(over)
		if err != nil || d <= 0 || d > maxCanaryWindow {
			return delivery.ReleaseCanaryReport{}, fmt.Errorf("canary_window %q must be > 0 and <= 24h", over)
		}
	}
	winRaw := strings.TrimSpace(firstNonEmpty(windowOverride, p.prof.CanaryWindow, "15m"))
	winDur, err := time.ParseDuration(winRaw)
	if err != nil || winDur <= 0 {
		winDur = 15 * time.Minute
		winRaw = "15m"
	} else if winDur > maxCanaryWindow {
		winDur = maxCanaryWindow
		winRaw = "24h"
	}
	now := time.Now().UTC()
	rep := delivery.ReleaseCanaryReport{
		Connector:    p.prof.Name,
		Provider:     "prometheus",
		ReleaseID:    strings.TrimSpace(releaseID),
		DeployedAt:   strings.TrimSpace(deployedAt),
		Window:       winRaw,
		State:        delivery.CanaryUnavailable,
		DashboardURL: delivery.SanitizeExternalHTTPURL(p.prof.APIBaseURL + "/graph"),
		CheckedAt:    now.Format(time.RFC3339),
	}
	if strings.TrimSpace(deployedAt) == "" || len(p.prof.Metrics) == 0 {
		return rep, nil
	}
	depTime, err := time.Parse(time.RFC3339, strings.TrimSpace(deployedAt))
	if err != nil {
		rep.Error = fmt.Sprintf("invalid deployed_at timestamp %q", deployedAt)
		return rep, nil
	}
	endTime := depTime.Add(winDur)
	rep.WindowEndAt = endTime.UTC().Format(time.RFC3339)
	evalTime := now
	if evalTime.After(endTime) {
		evalTime = endTime
	}

	keys := make([]string, 0, len(p.prof.Metrics))
	for k := range p.prof.Metrics {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	anyBreached := false
	anyAmbiguous := false
	anyMissing := false
	observedCount := 0
	okCount := 0
	var checks []delivery.CanaryMetricCheck
	for _, key := range keys {
		spec := p.prof.Metrics[key]
		dir := strings.ToLower(strings.TrimSpace(spec.Direction))
		if dir != "min" {
			dir = "max"
		}
		chk := delivery.CanaryMetricCheck{
			Key:       key,
			Unit:      spec.Unit,
			Threshold: spec.Threshold,
			Direction: dir,
		}
		q := strings.TrimSpace(spec.Query)
		if q == "" {
			chk.Status = "missing"
			anyMissing = true
			checks = append(checks, chk)
			continue
		}
		if spec.HasBaseline {
			chk.Baseline = spec.Baseline
			chk.HasBefore = true
		} else {
			beforeVal, beforeState, beforeCount, qErr := p.queryInstantScalar(ctx, q, depTime)
			if qErr != nil {
				return rep, qErr
			}
			if beforeState == sampleAmbiguous {
				chk.Status = "ambiguous"
				chk.SeriesCount = beforeCount
				anyAmbiguous = true
			} else if beforeState == sampleObserved {
				chk.Baseline = beforeVal
				chk.HasBefore = true
			}
		}
		afterVal, afterState, afterCount, qErr := p.queryInstantScalar(ctx, q, evalTime)
		if qErr != nil {
			return rep, qErr
		}
		switch afterState {
		case sampleAmbiguous:
			chk.Status = "ambiguous"
			chk.SeriesCount = afterCount
			anyAmbiguous = true
		case sampleMissing:
			if chk.Status != "ambiguous" {
				chk.Status = "missing"
			}
			anyMissing = true
		case sampleObserved:
			chk.Current = afterVal
			chk.HasAfter = true
			if chk.SeriesCount == 0 {
				chk.SeriesCount = 1
			}
			observedCount++
			if dir == "min" {
				chk.Breached = afterVal < spec.Threshold
			} else {
				chk.Breached = afterVal > spec.Threshold
			}
			if chk.Breached {
				chk.Status = "breached"
				anyBreached = true
			} else if chk.Status != "ambiguous" {
				chk.Status = "ok"
				okCount++
			}
		}
		checks = append(checks, chk)
	}
	rep.Metrics = checks
	switch {
	case anyBreached:
		rep.State = delivery.CanaryBreached
	case anyAmbiguous:
		rep.State = delivery.CanaryAmbiguous
	case len(checks) == 0 || observedCount == 0:
		rep.State = delivery.CanaryUnavailable
	case anyMissing:
		rep.State = delivery.CanaryMissing
	case now.Before(endTime):
		rep.State = delivery.CanaryObserving
	case okCount == len(checks):
		rep.State = delivery.CanaryHealthy
	default:
		rep.State = delivery.CanaryMissing
	}
	return rep, nil
}

type canarySampleStatus int

const (
	sampleMissing canarySampleStatus = iota
	sampleObserved
	sampleAmbiguous
)

func (p *PrometheusConnector) queryInstantScalar(ctx context.Context, promQL string, ts time.Time) (float64, canarySampleStatus, int, error) {
	u, err := url.Parse(p.prof.APIBaseURL + "/api/v1/query")
	if err != nil {
		return 0, sampleMissing, 0, err
	}
	qv := u.Query()
	qv.Set("query", promQL)
	qv.Set("time", strconv.FormatInt(ts.UTC().Unix(), 10))
	u.RawQuery = qv.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, sampleMissing, 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "nerv-governance-connector/1.0")
	if envName := strings.TrimSpace(p.prof.AuthEnv); envName != "" {
		if tok := strings.TrimSpace(os.Getenv(envName)); tok != "" {
			req.Header.Set("Authorization", "Bearer "+strings.TrimPrefix(tok, "Bearer "))
		}
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return 0, sampleMissing, 0, sanitizeHTTPError("prometheus", http.MethodGet, u.String(), err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if err != nil {
		return 0, sampleMissing, 0, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, sampleMissing, 0, fmt.Errorf("prometheus GET %s failed: HTTP %d", RedactedOrigin(p.prof.APIBaseURL), resp.StatusCode)
	}

	var payload struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string            `json:"resultType"`
			Result     []json.RawMessage `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return 0, sampleMissing, 0, fmt.Errorf("invalid prometheus response JSON: %w", err)
	}
	if payload.Status != "success" || len(payload.Data.Result) == 0 {
		return 0, sampleMissing, 0, nil
	}
	if payload.Data.ResultType == "scalar" {
		val, ok := parsePromSamplePair(payload.Data.Result)
		if !ok {
			return 0, sampleMissing, 0, nil
		}
		return val, sampleObserved, 1, nil
	}
	if len(payload.Data.Result) > 1 {
		return 0, sampleAmbiguous, len(payload.Data.Result), nil
	}
	var vecItem struct {
		Value []json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(payload.Data.Result[0], &vecItem); err != nil {
		return 0, sampleMissing, 0, nil
	}
	val, ok := parsePromSamplePair(vecItem.Value)
	if !ok {
		return 0, sampleMissing, 0, nil
	}
	return val, sampleObserved, 1, nil
}

func parsePromSamplePair(pair []json.RawMessage) (float64, bool) {
	if len(pair) < 2 {
		return 0, false
	}
	var s string
	if err := json.Unmarshal(pair[1], &s); err != nil {
		var fv float64
		if fErr := json.Unmarshal(pair[1], &fv); fErr == nil && !math.IsNaN(fv) && !math.IsInf(fv, 0) {
			return fv, true
		}
		return 0, false
	}
	fv, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(fv) || math.IsInf(fv, 0) {
		return 0, false
	}
	return fv, true
}

// QueryInstant executes a bounded, read-only PromQL instant query (`/api/v1/query`).
func (p *PrometheusConnector) QueryInstant(ctx context.Context, promQL, evalTime string) (port.PrometheusQueryResult, error) {
	q := strings.TrimSpace(promQL)
	if q == "" {
		return port.PrometheusQueryResult{}, fmt.Errorf("promql query is required")
	}
	u, err := url.Parse(p.prof.APIBaseURL + "/api/v1/query")
	if err != nil {
		return port.PrometheusQueryResult{}, err
	}
	qv := u.Query()
	qv.Set("query", q)
	if t := strings.TrimSpace(evalTime); t != "" {
		qv.Set("time", t)
	}
	u.RawQuery = qv.Encode()
	return p.doPromQLQuery(ctx, u.String())
}

// QueryRange executes a bounded, read-only PromQL range query (`/api/v1/query_range`).
func (p *PrometheusConnector) QueryRange(ctx context.Context, promQL, start, end, step string) (port.PrometheusQueryResult, error) {
	q := strings.TrimSpace(promQL)
	if q == "" {
		return port.PrometheusQueryResult{}, fmt.Errorf("promql query is required")
	}
	start = strings.TrimSpace(start)
	end = strings.TrimSpace(end)
	if start == "" || end == "" {
		return port.PrometheusQueryResult{}, fmt.Errorf("start and end are required for range queries")
	}
	step = strings.TrimSpace(step)
	if step == "" {
		step = "60s"
	}
	u, err := url.Parse(p.prof.APIBaseURL + "/api/v1/query_range")
	if err != nil {
		return port.PrometheusQueryResult{}, err
	}
	qv := u.Query()
	qv.Set("query", q)
	qv.Set("start", start)
	qv.Set("end", end)
	qv.Set("step", step)
	u.RawQuery = qv.Encode()
	return p.doPromQLQuery(ctx, u.String())
}

func (p *PrometheusConnector) doPromQLQuery(ctx context.Context, fullURL string) (port.PrometheusQueryResult, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fullURL, nil)
	if err != nil {
		return port.PrometheusQueryResult{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "nerv-governance-connector/1.0")
	if envName := strings.TrimSpace(p.prof.AuthEnv); envName != "" {
		if tok := strings.TrimSpace(os.Getenv(envName)); tok != "" {
			req.Header.Set("Authorization", "Bearer "+strings.TrimPrefix(tok, "Bearer "))
		}
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return port.PrometheusQueryResult{}, sanitizeHTTPError("prometheus", http.MethodGet, fullURL, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if err != nil {
		return port.PrometheusQueryResult{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return port.PrometheusQueryResult{}, fmt.Errorf("prometheus GET %s failed: HTTP %d", RedactedOrigin(p.prof.APIBaseURL), resp.StatusCode)
	}

	var payload struct {
		Status    string   `json:"status"`
		ErrorType string   `json:"errorType"`
		Error     string   `json:"error"`
		Warnings  []string `json:"warnings"`
		Data      struct {
			ResultType string          `json:"resultType"`
			Result     json.RawMessage `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return port.PrometheusQueryResult{}, fmt.Errorf("invalid prometheus response JSON: %w", err)
	}
	if payload.Status != "success" {
		errMsg := strings.TrimSpace(payload.Error)
		if errMsg == "" {
			errMsg = strings.TrimSpace(payload.ErrorType)
		}
		if errMsg == "" {
			errMsg = "unknown prometheus query error"
		}
		return port.PrometheusQueryResult{}, fmt.Errorf("prometheus query failed: %s", sanitizeSingleLineTitle(errMsg, 200))
	}

	out := port.PrometheusQueryResult{
		ResultType: strings.TrimSpace(payload.Data.ResultType),
		Warnings:   payload.Warnings,
	}
	switch out.ResultType {
	case "scalar", "string":
		var pair []any
		if err := json.Unmarshal(payload.Data.Result, &pair); err == nil {
			out.Scalar = pair
		}
	case "vector", "matrix":
		var rawSeries []struct {
			Metric map[string]string `json:"metric"`
			Value  []any             `json:"value"`
			Values [][]any           `json:"values"`
		}
		if err := json.Unmarshal(payload.Data.Result, &rawSeries); err != nil {
			return port.PrometheusQueryResult{}, fmt.Errorf("invalid prometheus %s result: %w", out.ResultType, err)
		}
		if len(rawSeries) > maxPromMCPSeries {
			rawSeries = rawSeries[:maxPromMCPSeries]
			out.Truncated = true
		}
		out.Series = make([]port.PrometheusSeries, 0, len(rawSeries))
		for _, item := range rawSeries {
			vals := item.Values
			if len(vals) > maxPromMCPSamplesPerSeries {
				vals = vals[len(vals)-maxPromMCPSamplesPerSeries:]
				out.Truncated = true
			}
			out.Series = append(out.Series, port.PrometheusSeries{
				Metric: item.Metric,
				Value:  item.Value,
				Values: vals,
			})
		}
	}
	return out, nil
}
