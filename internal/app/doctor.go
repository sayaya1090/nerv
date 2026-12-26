package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// SandboxDoctorStatus reports kernel-level OS process sandbox availability (`sandbox-exec` on macOS, `bwrap` on Linux).
type SandboxDoctorStatus struct {
	OS            string `json:"os"`
	Tool          string `json:"tool"`
	BinaryPath    string `json:"binary_path,omitempty"`
	Available     bool   `json:"available"`
	DisabledByEnv bool   `json:"disabled_by_env"`
	Passed        bool   `json:"passed"`
	Detail        string `json:"detail,omitempty"`
}

// VaultDoctorEntry reports directory accessibility for a configured local Markdown Vault.
type VaultDoctorEntry struct {
	Name       string    `json:"name"`
	Zone       zone.Zone `json:"zone"`
	Accessible bool      `json:"accessible"`
	Detail     string    `json:"detail,omitempty"`
}

// ConnectorDoctorEntry summarizes a configured external integration's readiness and auth env presence.
type ConnectorDoctorEntry struct {
	Name     string    `json:"name"`
	Provider string    `json:"provider"`
	Zone     zone.Zone `json:"zone"`
	Target   string    `json:"target"`
}

// DoctorReport aggregates deployment_tier validation, OS sandbox probes, CLI delegate probes, and Vault/Connector checks.
type DoctorReport struct {
	DeploymentTier string                 `json:"deployment_tier"`
	TierMode       string                 `json:"tier_mode"` // "declared" | "inferred"
	TierPassed     bool                   `json:"tier_passed"`
	TierViolations []string               `json:"tier_violations,omitempty"`
	Sandbox        SandboxDoctorStatus    `json:"sandbox"`
	Delegates      []port.ProbeResult     `json:"delegates"`
	Vaults         []VaultDoctorEntry     `json:"vaults,omitempty"`
	Connectors     []ConnectorDoctorEntry `json:"connectors,omitempty"`
	OverallPassed  bool                   `json:"overall_passed"`
	CheckedAt      string                 `json:"checked_at"`
}

// InspectOSSandbox checks kernel sandbox binary presence and `NERV_DISABLE_OS_SANDBOX` posture.
func InspectOSSandbox(effectiveTier string) SandboxDoctorStatus {
	disabled := os.Getenv("NERV_DISABLE_OS_SANDBOX") == "1"
	st := SandboxDoctorStatus{
		OS:            runtime.GOOS,
		DisabledByEnv: disabled,
	}
	switch runtime.GOOS {
	case "darwin":
		st.Tool = "sandbox-exec"
		if info, err := os.Stat("/usr/bin/sandbox-exec"); err == nil && !info.IsDir() {
			st.BinaryPath = "/usr/bin/sandbox-exec"
			st.Available = true
		} else if p, lErr := exec.LookPath("sandbox-exec"); lErr == nil {
			st.BinaryPath = p
			st.Available = true
		}
	case "linux":
		st.Tool = "bwrap"
		if p, err := exec.LookPath("bwrap"); err == nil {
			st.BinaryPath = p
			avail, detail := checkLinuxBwrapDoctor(p, probeLinuxBwrap)
			st.Available = avail
			st.Detail = detail
		}
	default:
		st.Tool = "unsupported"
	}

	if disabled && (effectiveTier == "airgapped" || effectiveTier == "vpc-private") {
		st.Passed = false
		st.Detail = "NERV_DISABLE_OS_SANDBOX=1 설정은 airgapped 및 vpc-private 등급에서 금지됩니다"
		return st
	}
	if disabled {
		st.Passed = true
		st.Detail = "환경변수로 OS 샌드박스가 비활성화됨 (개발 모드)"
		return st
	}
	st.Passed = st.Available
	if st.Detail == "" {
		if st.Available {
			st.Detail = "커널 격리 도구 사용 가능 (" + st.BinaryPath + ")"
		} else {
			st.Detail = st.Tool + " 실행 파일을 찾을 수 없습니다 (기본 fail-closed 차단)"
		}
	}
	return st
}

const minBubblewrapVersion = "0.5.0"

func checkLinuxBwrapDoctor(bwrapPath string, probe func(string) (string, bool, error)) (bool, string) {
	ver, _, err := probe(bwrapPath)
	if err != nil {
		return false, err.Error()
	}
	if ver != "" {
		return true, fmt.Sprintf("커널 격리 도구 사용 가능 (%s, bubblewrap %s >= %s)", bwrapPath, ver, minBubblewrapVersion)
	}
	return true, fmt.Sprintf("커널 격리 도구 사용 가능 (%s, --perms 지원 확인)", bwrapPath)
}

func probeLinuxBwrap(bwrapBin string) (string, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, vErr := exec.CommandContext(ctx, bwrapBin, "--version").CombinedOutput()
	if vErr == nil {
		for _, field := range strings.Fields(string(out)) {
			cand := strings.TrimRight(strings.TrimPrefix(strings.TrimSpace(field), "v"), ",;)")
			parts := strings.Split(cand, ".")
			if len(parts) < 2 || len(parts) > 3 {
				continue
			}
			maj, err1 := strconv.Atoi(parts[0])
			min, err2 := strconv.Atoi(parts[1])
			if err1 != nil || err2 != nil || maj < 0 || min < 0 {
				continue
			}
			if maj > 0 || (maj == 0 && min >= 5) {
				return cand, true, nil
			}
			return cand, false, fmt.Errorf(
				"linux bwrap sandbox requires bubblewrap >= %s (for --perms), found %s at %s; upgrade bubblewrap or place bwrap >= %s earlier in PATH",
				minBubblewrapVersion, cand, bwrapBin, minBubblewrapVersion,
			)
		}
	}
	helpCtx, helpCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer helpCancel()
	helpOut, hErr := exec.CommandContext(helpCtx, bwrapBin, "--help").CombinedOutput()
	if hErr == nil && strings.Contains(string(helpOut), "--perms") {
		return "", true, nil
	}
	if vErr != nil {
		return "", false, fmt.Errorf("linux bwrap sandbox probe failed (%s --version): %w", bwrapBin, vErr)
	}
	return "", false, fmt.Errorf("linux bwrap sandbox requires bubblewrap >= %s with --perms support (%s)", minBubblewrapVersion, bwrapBin)
}

// RunDoctor executes live system diagnostics across deployment_tier ledger state, OS sandbox, delegates, vaults, and connectors.
func (s *Service) RunDoctor(ctx context.Context, effectiveTier, tierMode string, configViolations []string, probeOverrides map[string]port.DelegateAdapter) DoctorReport {
	violations := slices.Clone(configViolations)
	tier := strings.TrimSpace(effectiveTier)
	if tier == "" {
		tier = string(s.DeploymentTier())
	}
	if tier == "" {
		tier = "hybrid-zones"
		if tierMode == "" {
			tierMode = "inferred"
		}
	}
	if tierMode == "" {
		tierMode = "declared"
	}

	if tier == "airgapped" || tier == "vpc-private" {
		if seats, err := s.ListSeats(ctx, zone.Secure); err != nil {
			violations = append(violations, "failed to inspect seats under "+tier+" tier: "+err.Error())
		} else {
			for _, st := range seats {
				if st.Zone == zone.Open {
					violations = append(violations, "seat "+st.SeatID+" uses open zone under "+tier+" tier")
				}
			}
		}
		if rows, _, err := s.Dashboard(ctx); err != nil {
			violations = append(violations, "failed to inspect cases under "+tier+" tier: "+err.Error())
		} else {
			for _, row := range rows {
				if row.Case != nil && row.Case.Zone == zone.Open {
					violations = append(violations, "case "+row.Case.ID+" uses open zone under "+tier+" tier")
				}
			}
		}
		if issues, err := s.ListIssues(ctx, zone.Secure); err != nil {
			violations = append(violations, "failed to inspect issues under "+tier+" tier: "+err.Error())
		} else {
			for _, iss := range issues {
				if iss.Zone == zone.Open {
					violations = append(violations, "issue "+iss.IssueID+" uses open zone under "+tier+" tier")
				}
			}
		}
	}

	sandbox := InspectOSSandbox(tier)
	if !sandbox.Passed && sandbox.DisabledByEnv {
		violations = append(violations, sandbox.Detail)
	}

	harnesses := []string{"magi", "agy", "claude", "codex", "opencode"}
	delegates := make([]port.ProbeResult, 0, len(harnesses))
	for _, h := range harnesses {
		var d port.DelegateAdapter
		if probeOverrides != nil {
			d = probeOverrides[h]
		}
		if d == nil && s.delegates != nil {
			d = s.delegates[h]
		}
		if d == nil {
			delegates = append(delegates, port.ProbeResult{
				Delegate:    h,
				Version:     "unconfigured",
				ModelFamily: h,
				Healthy:     false,
			})
			continue
		}
		res, err := d.Probe(ctx)
		if err != nil || !res.Healthy {
			ver := "not found"
			if err != nil {
				ver = err.Error()
			}
			delegates = append(delegates, port.ProbeResult{
				Delegate:    h,
				Version:     ver,
				ModelFamily: d.ModelFamily(),
				Healthy:     false,
			})
			continue
		}
		res.Delegate = h
		delegates = append(delegates, res)
	}

	var vaultEntries []VaultDoctorEntry
	for _, vc := range s.ListVaults(zone.Secure) {
		ve := VaultDoctorEntry{Name: vc.Name, Zone: vc.Zone}
		if _, err := evalExistingVaultDir(vc.Path); err == nil {
			ve.Accessible = true
			ve.Detail = "정상 접근 가능"
		} else {
			ve.Accessible = false
			ve.Detail = "디렉터리 접근 불가"
		}
		vaultEntries = append(vaultEntries, ve)
	}

	var connEntries []ConnectorDoctorEntry
	if conns, err := s.ListConnectors(zone.Secure); err == nil {
		for _, c := range conns {
			connEntries = append(connEntries, ConnectorDoctorEntry{
				Name:     c.Name,
				Provider: c.Provider,
				Zone:     c.Zone,
				Target:   c.Target,
			})
		}
	}

	tierPassed := len(violations) == 0
	return DoctorReport{
		DeploymentTier: tier,
		TierMode:       tierMode,
		TierPassed:     tierPassed,
		TierViolations: violations,
		Sandbox:        sandbox,
		Delegates:      delegates,
		Vaults:         vaultEntries,
		Connectors:     connEntries,
		OverallPassed:  tierPassed && sandbox.Passed,
		CheckedAt:      time.Now().UTC().Format(time.RFC3339),
	}
}
