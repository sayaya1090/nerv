package app

import (
	"encoding/hex"

	"github.com/sayaya1090/nerv/internal/core/delivery"
)

// Emitted only after both binaries, the independent restart, healthz and
// the installed pair have been verified. Never infer steps from log text.
type selfDeploySteps struct {
	Branch    string `json:"branch"`
	Fetched   bool   `json:"fetched"`
	Console   bool   `json:"assembled_console"`
	Restarted bool   `json:"pair_restarted"`
	Health    bool   `json:"healthz"`
}

const (
	oldDeployBranch = "머지된 main 브랜치 로컬 git fetch & git pull --ff-only 반영 및 배포 커밋 SHA 일치 확인"
	deployBranch    = "배포 대상 브랜치 fetch 및 후보 전체 SHA와 HEAD 일치 확인 (릴리즈 브랜치 배포 시 main 백머지는 사후 진행)"
	deployBuild     = "GWT 콘솔(assembleConsole) 및 Go 본 서버 바이너리 임시 경로 빌드 완료 확인"
	deployRestart   = "직전 바이너리 백업(nerv.prev) 후 원자적 교체 및 OS 서비스 매니저(launchd/systemd) 독립 재시작 확인"
	deployConsole   = "재시작 후 /healthz 및 주요 콘솔 화면 정상 응답 확인 (실패 시 자동 롤백 여부 점검)"
)

// Preserve the exact identity of existing plans pinned by prerequisiteScope.
func normalizeDeployLabels(m *delivery.TestMilestone) {
	for i, it := range m.Checklist {
		m.Checklist[i].Label = deployCheckLabel(it)
	}
}

// Existing plans retain their stored labels for prerequisite scope matching.
func deployCheckLabel(it delivery.ChecklistItem) string {
	if it.ID == "chk-1" && it.Label == oldDeployBranch {
		return deployBranch
	}
	return it.Label
}

func recordDeploymentChecks(r delivery.Release, m *delivery.TestMilestone, rc *ScriptMilestoneReceipt) {
	sha := r.Deployment.CandidateSHA
	var proof *selfDeploySteps
	if m.Status == delivery.MilestonePassed && rc != nil && rc.ReleaseID == r.ReleaseID && rc.MilestoneID == m.MilestoneID && isHexCommitSHA(sha) && rc.CandidateSHA == sha && rc.Head == sha {
		proof = rc.Deploy
	}
	branch := r.EffectiveReleaseBranch()
	if branch == "" {
		branch = r.EffectiveBaseBranch()
	}
	for i := range m.Checklist {
		it := &m.Checklist[i]
		it.Checked, it.CheckedBy, it.CheckedAt = false, "", ""
		if m.Status != delivery.MilestonePassed {
			continue
		}
		label := deployCheckLabel(*it)
		detail := "수동 확인 필요 · " + label
		ok := false
		if proof != nil {
			switch {
			case it.ID == "chk-1" && label == deployBranch:
				if proof.Fetched && proof.Branch == branch {
					detail = branch + " fetch · HEAD 일치"
					ok = true
				}
			case it.ID == "chk-2" && it.Label == deployBuild:
				if proof.Console {
					detail = "assembleConsole · nerv · nerv-web 빌드 완료"
					ok = true
				}
			case it.ID == "chk-3" && it.Label == deployRestart:
				if digest, err := hex.DecodeString(rc.BackupDigest); err == nil && len(digest) == 32 && proof.Restarted && proof.Health {
					detail = "교체·재시작 완료 · backup_manifest_sha256=" + rc.BackupDigest
					ok = true
				}
			case it.ID == "chk-4" && it.Label == deployConsole && proof.Health:
				detail = "/healthz 통과 · 주요 콘솔 화면 정상 응답 수동 확인 필요"
			}
		}
		if ok {
			it.Checked, it.CheckedBy, it.CheckedAt = true, "release_script", m.CompletedAt
		}
		m.Evidence = append(m.Evidence, delivery.TestEvidence{Name: m.MilestoneID + "/" + it.ID, Value: sha + " · " + detail})
	}
}
