package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

var ErrDelegateUnavailable = errors.New("assigned delegate is unavailable (quota_exhausted, auth_expired, or unreachable); failover decision queued")

// SeatRoutingUpdate specifies axes to hot-swap on a Seat (Delegate harness, EndpointProfile, Model,
// boundary Template NewArchetypeID, RequiredCapabilities, and/or custom NewInstructions) while keeping its RoleDossier intact.
type SeatRoutingUpdate struct {
	NewSeatID               string
	NewArchetypeID          archetype.ID
	NewRequiredCapabilities *[]archetype.Capability
	NewDelegate             string
	NewEndpoint             *zone.EndpointProfile
	ClearEndpoint           bool
	NewModel                string
	ClearModel              bool
	NewRepoID               *string
	NewAllowedNamespaces    *[]string
	NewConsultWritablePaths *[]string
	NewFolder               *string
	NewStartDir             *string
	NewResponsibility       *string
	NewInstructions         *string
	Reason                  string
	DecisionID              string
}

// RecordDelegateStatus persists a live health/quota transition to the target Zone's global ledger.
func (s *Service) RecordDelegateStatus(ctx context.Context, st telemetry.DelegateStatus) error {
	if !st.Zone.Valid() {
		return zone.ErrInvalidZone
	}
	if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
		return err
	}
	if !st.State.Valid() {
		return fmt.Errorf("invalid delegate health state %q", st.State)
	}
	if st.Zone == zone.Open && strings.TrimSpace(st.ActiveCaseID) != "" {
		openCases := s.openZoneCaseIDSet(ctx)
		if !openCases[strings.TrimSpace(st.ActiveCaseID)] {
			st.ActiveCaseID = ""
			st.ActiveTaskID = ""
		}
	}
	q := st.Quota
	if (q.RemainingPct < 0 && q.RemainingPct != -1) || q.RemainingPct > 100 || q.UsedUSD < 0 || q.LimitUSD < 0 || q.UsedTokens < 0 || q.LimitTokens < 0 {
		return errors.New("invalid reported quota window")
	}
	st.ApplyQuotaHeadroom()
	if st.UpdatedAt == "" {
		st.UpdatedAt = time.Now().Format(time.RFC3339)
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = s.store.AppendGlobal(ctx, st.Zone, ledger.Event{
		Type:  ledger.DelegateStatusChanged,
		Zone:  st.Zone,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:  b,
	})
	return err
}

// ListDelegateStatuses reconstructs the latest operational health & quota state of each runtime binding.
func (s *Service) ListDelegateStatuses(ctx context.Context, readerZone zone.Zone) ([]telemetry.DelegateStatus, error) {
	return s.ListDelegateStatusesWithOpenCases(ctx, readerZone, nil)
}

// ListDelegateStatusesWithOpenCases reconstructs DelegateStatuses while reusing a precomputed `openCases` set
// when non-nil so Web BFF queries never re-read every Case ledger twice.
func (s *Service) ListDelegateStatusesWithOpenCases(ctx context.Context, readerZone zone.Zone, openCases map[string]bool) ([]telemetry.DelegateStatus, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	zones := []zone.Zone{zone.Open}
	if readerZone == zone.Secure {
		zones = []zone.Zone{zone.Secure, zone.Open}
	}
	type seatRoute struct {
		endpoint string
		model    string
	}
	byKey := make(map[string]telemetry.DelegateStatus)
	activeSeats := make(map[string]archetype.Seat)
	switchedAfterStatus := make(map[string]bool)
	for _, z := range zones {
		evs, err := s.store.ReadGlobal(ctx, readerZone, z, 0)
		if err != nil {
			return nil, err
		}
		for _, ev := range evs {
			switch ev.Type {
			case ledger.SeatProvisioned:
				var st archetype.Seat
				if json.Unmarshal(ev.Data, &st) == nil && st.SeatID != "" {
					activeSeats[string(st.Zone)+":"+st.SeatID] = st
				}
			case ledger.SeatDelegateSwitched:
				var sw struct {
					NewDelegate string `json:"new_delegate"`
				}
				if json.Unmarshal(ev.Data, &sw) == nil && sw.NewDelegate != "" {
					switchedAfterStatus[string(z)+":"+sw.NewDelegate] = true
				}
			case ledger.DelegateStatusChanged:
				var st telemetry.DelegateStatus
				if err := json.Unmarshal(ev.Data, &st); err != nil {
					return nil, err
				}
				k := string(st.Zone) + ":" + st.Delegate
				byKey[k] = st
				delete(switchedAfterStatus, k)
			}
		}
	}
	routeByDelegate := make(map[string]seatRoute)
	seatKeys := make([]string, 0, len(activeSeats))
	for sk := range activeSeats {
		seatKeys = append(seatKeys, sk)
	}
	slices.Sort(seatKeys)
	for _, sk := range seatKeys {
		st := activeSeats[sk]
		if st.Delegate == "" {
			continue
		}
		dk := string(st.Zone) + ":" + st.Delegate
		cur := routeByDelegate[dk]
		if cur.endpoint == "" && st.EndpointProfile != "" {
			cur.endpoint = st.EndpointProfile
		}
		if cur.model == "" && st.Model != "" {
			cur.model = st.Model
		}
		routeByDelegate[dk] = cur
	}
	if readerZone == zone.Open && openCases == nil {
		openCases = s.openZoneCaseIDSet(ctx)
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]telemetry.DelegateStatus, 0, len(keys))
	for _, k := range keys {
		item := byKey[k]
		if switchedAfterStatus[k] {
			item.Quota = telemetry.QuotaWindow{RemainingPct: -1}
		}
		if rt, ok := routeByDelegate[k]; ok {
			if item.Endpoint == "" || switchedAfterStatus[k] {
				if rt.endpoint != "" {
					item.Endpoint = rt.endpoint
				}
			}
			if item.Model == "" || switchedAfterStatus[k] {
				if rt.model != "" {
					item.Model = rt.model
				}
			}
		}
		if readerZone == zone.Open && item.ActiveCaseID != "" && !openCases[item.ActiveCaseID] {
			item.ActiveCaseID = ""
			item.ActiveTaskID = ""
		}
		out = append(out, item)
	}
	return out, nil
}

// SwitchSeatDelegate is a convenience wrapper around SwitchSeatRouting for delegate-only hot-swaps.
func (s *Service) SwitchSeatDelegate(ctx context.Context, seatID string, seatZone zone.Zone, newDelegate, reason, decisionID string) error {
	return s.SwitchSeatRouting(ctx, seatID, seatZone, SeatRoutingUpdate{
		NewDelegate: newDelegate,
		Reason:      reason,
		DecisionID:  decisionID,
	})
}

// SwitchSeatRouting hot-swaps a Seat's Model, EndpointProfile (provider), and/or Delegate harness
// while enforcing Zone EndpointProfile binding rules and preserving its RoleDossier intact!
func (s *Service) SwitchSeatRouting(ctx context.Context, seatID string, seatZone zone.Zone, upd SeatRoutingUpdate) error {
	if err := s.checkZoneAllowedByTier(seatZone); err != nil {
		return err
	}
	seats, err := s.ListSeats(ctx, seatZone)
	if err != nil {
		return err
	}
	seat, ok := seats[seatID]
	if !ok {
		return fmt.Errorf("seat %q not found in zone %s", seatID, seatZone)
	}
	if err := s.checkZoneAllowedByTier(seat.Zone); err != nil {
		return err
	}
	prevDel, prevEP, prevMod := seat.Delegate, seat.EndpointProfile, seat.Model
	capsChanged := false
	renamed := false
	newSeatID := strings.TrimSpace(upd.NewSeatID)
	if newSeatID != "" && newSeatID != seatID {
		for _, ar := range s.ListActiveRuns(zone.Secure) {
			if ar.SeatID == seatID {
				return fmt.Errorf("현재 실행 중인 작업이 있는 담당 에이전트(%s)는 종료 후 이름을 변경할 수 있습니다", seatID)
			}
		}
		allSeats, err := s.ListSeats(ctx, zone.Secure)
		if err != nil {
			return err
		}
		if _, dup := allSeats[newSeatID]; dup {
			return fmt.Errorf("이미 등록된 에이전트 이름입니다 (%s)", newSeatID)
		}
		seat.SeatID = newSeatID
		renamed = true
	}

	if upd.NewArchetypeID != "" {
		spec, ok := archetype.Lookup(upd.NewArchetypeID)
		if !ok {
			return fmt.Errorf("%w: %q", archetype.ErrUnknownArchetype, upd.NewArchetypeID)
		}
		seat.ArchetypeID = spec.ID
		seat.ToolPresets = spec.DefaultPresetsForZone(seat.Zone)
	}
	if upd.NewRequiredCapabilities != nil {
		normCaps, cErr := archetype.NormalizeCapabilities(*upd.NewRequiredCapabilities)
		if cErr != nil {
			return cErr
		}
		capsChanged = !slices.Equal(seat.RequiredCapabilities, normCaps)
		seat.RequiredCapabilities = normCaps
	}
	if upd.ClearEndpoint {
		seat.EndpointProfile = ""
	} else if upd.NewEndpoint != nil {
		if err := s.checkZoneAllowedByTier(upd.NewEndpoint.Zone); err != nil {
			return err
		}
		if err := zone.ValidateSeatBinding(seat.Zone, *upd.NewEndpoint); err != nil {
			return err
		}
		seat.EndpointProfile = upd.NewEndpoint.Name
	}
	if strings.TrimSpace(upd.NewDelegate) != "" {
		seat.Delegate = strings.TrimSpace(upd.NewDelegate)
	}
	if upd.ClearModel {
		seat.Model = ""
	} else if upd.NewModel != "" {
		if err := archetype.ValidateModelIdentifier(upd.NewModel); err != nil {
			return err
		}
		seat.Model = upd.NewModel
	}
	if upd.NewFolder != nil {
		cleanFolder := strings.TrimSpace(*upd.NewFolder)
		if cleanFolder != "" {
			if seat.Zone != zone.Secure {
				return errors.New("folder requires a secure seat")
			}
			folder, err := s.InspectSeatFolder(ctx, cleanFolder)
			if err != nil {
				return err
			}
			seat.Folder, seat.RepoRoot, seat.RepoID = folder.Path, folder.RepoRoot, folder.RepoID
			seat.StartDir = ""
		} else {
			seat.Folder = ""
			seat.RepoRoot = ""
		}
	}
	if upd.NewRepoID != nil && seat.Folder == "" {
		cleanRepo := strings.TrimSpace(*upd.NewRepoID)
		if err := s.validateSeatRepoID(cleanRepo); err != nil {
			return err
		}
		seat.RepoID = cleanRepo
	}
	if upd.NewAllowedNamespaces != nil {
		var cleanNS []string
		for _, ns := range *upd.NewAllowedNamespaces {
			if trimmed := strings.TrimSpace(ns); trimmed != "" {
				cleanNS = append(cleanNS, trimmed)
			}
		}
		if len(cleanNS) > 0 {
			seat.AllowedNamespaces = cleanNS
		}
	}
	if upd.NewConsultWritablePaths != nil {
		normCW, cwErr := archetype.NormalizeConsultWritablePaths(*upd.NewConsultWritablePaths)
		if cwErr != nil {
			return cwErr
		}
		seat.ConsultWritablePaths = normCW
	}
	if upd.NewStartDir != nil && seat.Folder == "" {
		cleanStartDir := strings.TrimSpace(*upd.NewStartDir)
		if cleanStartDir == "." {
			cleanStartDir = ""
		}
		if cleanStartDir != "" {
			if seat.Zone != zone.Secure {
				return errors.New("start_dir requires a repository-backed secure seat")
			}
			if _, err := archetype.ResolveStartDir(s.seatRepoRootPath(seat), cleanStartDir); err != nil {
				return err
			}
			cleanStartDir = filepath.Clean(cleanStartDir)
		}
		seat.StartDir = cleanStartDir
	}
	if upd.NewResponsibility != nil {
		cleanResp := strings.TrimSpace(strings.ReplaceAll(*upd.NewResponsibility, "\r\n", "\n"))
		if seat.Zone == zone.Open && cleanResp != "" && s.declass != nil {
			if scan := s.declass.Scan(cleanResp); !scan.Passed {
				return fmt.Errorf("%w: open-zone seat responsibility blocked by declassification scanner (%s)",
					zone.ErrZoneWriteDownDenied, strings.Join(scan.Findings, "; "))
			}
		}
		seat.Responsibility = cleanResp
	}
	if upd.NewInstructions != nil {
		cleanInst := strings.TrimSpace(*upd.NewInstructions)
		if err := archetype.ValidateInstructions(cleanInst); err != nil {
			return err
		}
		if seat.Zone == zone.Open && cleanInst != "" && s.declass != nil {
			if scan := s.declass.Scan(cleanInst); !scan.Passed {
				return fmt.Errorf("%w: open-zone seat instructions blocked by declassification scanner (%s)",
					zone.ErrZoneWriteDownDenied, strings.Join(scan.Findings, "; "))
			}
		}
		seat.Instructions = cleanInst
	}
	var checkEP zone.EndpointProfile
	var hasCheckEP bool
	if !upd.ClearEndpoint {
		if upd.NewEndpoint != nil {
			checkEP = *upd.NewEndpoint
			hasCheckEP = true
		} else if epPtr, epErr := s.resolveSeatEndpoint(seat.Zone, seat.EndpointProfile); epErr == nil && epPtr != nil {
			checkEP = *epPtr
			hasCheckEP = true
		}
	}
	routeChanged := prevDel != seat.Delegate || prevEP != seat.EndpointProfile || prevMod != seat.Model || upd.NewArchetypeID != "" || capsChanged
	if spec, ok := archetype.Lookup(seat.ArchetypeID); ok && routeChanged {
		if !spec.Legacy {
			if strings.TrimSpace(seat.EndpointProfile) != "" {
				if !hasCheckEP || !slices.Contains(checkEP.Harnesses, seat.Delegate) {
					return fmt.Errorf("%w: endpoint %q must declare harness %q", archetype.ErrTemplateDelegateIncompatible, seat.EndpointProfile, seat.Delegate)
				}
			}
			if hasCheckEP || (s.delegates != nil && s.delegates[seat.Delegate] != nil) {
				if _, err := matchRequiredCapabilities(seat.EffectiveRequiredCapabilities(), s.delegates[seat.Delegate]); err != nil {
					return err
				}
			}
		} else if len(seat.RequiredCapabilities) > 0 && s.delegates != nil && s.delegates[seat.Delegate] != nil {
			if _, err := matchRequiredCapabilities(seat.RequiredCapabilities, s.delegates[seat.Delegate]); err != nil {
				return err
			}
		}
	}
	if hasCheckEP {
		if !s.isEndpointAuthAvailable(checkEP) {
			return fmt.Errorf("%w: endpoint %q (auth_mode=%s)", ErrEndpointAuthUnavailable, checkEP.Name, checkEP.AuthMode)
		}
		if err := archetype.ValidateSeat(seat, checkEP); err != nil {
			return err
		}
	} else if strings.TrimSpace(seat.EndpointProfile) == "" {
		if err := archetype.ValidateSeat(seat, zone.EndpointProfile{}); err != nil {
			return err
		}
	}

	swPayload := map[string]any{
		"seat_id":       seat.SeatID,
		"prev_delegate": prevDel,
		"new_delegate":  seat.Delegate,
		"prev_endpoint": prevEP,
		"new_endpoint":  seat.EndpointProfile,
		"prev_model":    prevMod,
		"new_model":     seat.Model,
		"reason":        upd.Reason,
		"decision_id":   upd.DecisionID,
	}
	if renamed {
		swPayload["prev_seat_id"] = seatID
		swPayload["new_seat_id"] = seat.SeatID
	}
	swBytes, err := json.Marshal(swPayload)
	if err != nil {
		return err
	}
	provBytes, err := json.Marshal(seat)
	if err != nil {
		return err
	}
	events := []ledger.Event{
		{
			Type:  ledger.SeatDelegateSwitched,
			Zone:  seat.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: "local"},
			Data:  swBytes,
		},
		{
			Type:  ledger.SeatProvisioned,
			Zone:  seat.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
			Data:  provBytes,
		},
	}
	if renamed {
		retireBytes, err := json.Marshal(map[string]any{
			"seat_id": seatID,
			"zone":    seat.Zone,
			"reason":  "renamed to " + seat.SeatID,
		})
		if err != nil {
			return err
		}
		events = append(events, ledger.Event{
			Type:  ledger.SeatRetired,
			Zone:  seat.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: "local"},
			Data:  retireBytes,
		})
	}
	if _, err := s.store.AppendGlobal(ctx, seat.Zone, events...); err != nil {
		return err
	}
	if renamed {
		if s.dossiers != nil {
			if existing, dErr := s.dossiers.LoadDossier(ctx, seatID, seat.Zone); dErr == nil && existing != nil {
				migrated := *existing
				migrated.SeatID = seat.SeatID
				migrated.ArchetypeID = seat.ArchetypeID
				_ = s.dossiers.SaveDossier(ctx, &migrated)
			}
		}
		s.renameSeatInWorkspaces(seatID, seat.SeatID)
	}
	return nil
}

func (s *Service) escalateDelegateFailover(
	ctx context.Context,
	p pact.Pact,
	task pact.Task,
	seatEndpoint, seatModel, modelFamily string,
	cls telemetry.FailureClassification,
	rawErr string,
) error {
	st := telemetry.DelegateStatus{
		Delegate:     task.Delegate,
		ModelFamily:  modelFamily,
		Model:        seatModel,
		Endpoint:     seatEndpoint,
		Zone:         task.Zone,
		State:        cls.State,
		ActiveCaseID: p.CaseID,
		ActiveTaskID: task.TaskID,
		ActiveSeatID: task.Seat,
		Quota:        telemetry.QuotaWindow{RemainingPct: -1},
		LastError:    rawErr,
		RecoveryHint: cls.RecoveryHint,
	}
	if cls.State == telemetry.StateQuotaExhausted {
		st.Quota.RemainingPct = 0
	}
	if err := s.RecordDelegateStatus(ctx, st); err != nil {
		return err
	}

	fleet, err := s.ListDelegateStatuses(ctx, task.Zone)
	if err != nil {
		return err
	}
	known := make(map[string]bool, len(fleet))
	for _, f := range fleet {
		if f.Zone == task.Zone {
			known[f.Delegate] = true
		}
	}
	for name, del := range s.delegates {
		if !known[name] {
			fleet = append(fleet, telemetry.DelegateStatus{
				Delegate:    name,
				ModelFamily: del.ModelFamily(),
				Zone:        task.Zone,
				State:       telemetry.StateHealthy,
				Quota:       telemetry.QuotaWindow{RemainingPct: 100},
			})
		}
	}
	seats, _ := s.ListSeats(ctx, task.Zone)
	seat, hasSeat := seats[task.Seat]
	var filteredFleet []telemetry.DelegateStatus
	for _, f := range fleet {
		if hasSeat && s.validateTaskDelegateForSeat(task, seat, f.Delegate) != nil && f.Delegate != task.Delegate {
			continue
		}
		filteredFleet = append(filteredFleet, f)
	}
	plan := telemetry.SuggestRecoveryPlan(task.Zone, task.Delegate, seatEndpoint, seatModel, s.endpointsSnapshot(), filteredFleet)

	var opts []caseflow.DecisionOption
	recommended := "wait_for_reset"
	for i, act := range plan {
		prefix := ""
		if i == 0 {
			prefix = "(권장) "
			recommended = act.OptionID
		}
		opts = append(opts, caseflow.DecisionOption{
			OptionID:        act.OptionID,
			Label:           prefix + act.Label,
			ExpectedOutcome: "Role Dossier 도메인 기억을 그대로 승계해 즉시 작업 속행",
			Risk:            "Verify Cell 동일 검증 관문 통과 필수",
		})
	}
	opts = append(opts, caseflow.DecisionOption{
		OptionID:        "wait_for_reset",
		Label:           "쿼터 리셋 또는 프로바이더 복구 시점까지 대기",
		ExpectedOutcome: "기존 모델/프로바이더/하네스 유지",
		Risk:            "리셋 시각까지 케이스 내리막 일정 지연",
	})

	var approveOpts []string
	for _, o := range opts {
		if o.OptionID != "wait_for_reset" {
			approveOpts = append(approveOpts, o.OptionID)
		}
	}
	decID := fmt.Sprintf("dec_failover_%s_%s", p.CaseID, task.TaskID)
	dec := caseflow.DecisionItem{
		DecisionID:     decID,
		RefID:          task.Seat,
		CaseID:         p.CaseID,
		Kind:           caseflow.KindDelegateFailover,
		BlockingCase:   true,
		Headline:       fmt.Sprintf("에이전트 '%s' 가용 불가(%s) — Seat '%s' 모델/프로바이더/하네스 전환 요청", task.Delegate, cls.State, task.Seat),
		BlockingImpact: fmt.Sprintf("전환 또는 복구 전까지 %s 태스크 실행 대기", task.TaskID),
		TriedAndEvidence: []string{
			fmt.Sprintf("상태 분류: %s (%s)", cls.State, cls.RecoveryHint),
			fmt.Sprintf("원인 출력: %s", rawErr),
		},
		Options:        opts,
		ApproveOptions: approveOpts,
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: recommended,
	}
	decBytes, _ := json.Marshal(dec)
	mvBytes, _ := json.Marshal(hillMovedPayload{
		From: caseflow.CellRunning, To: caseflow.BlockedOnDecision, ResumeTarget: caseflow.CellRunning,
		Reason: fmt.Sprintf("delegate %s entered %s", task.Delegate, cls.State),
	})
	if _, err := s.store.AppendCase(ctx, p.CaseID,
		ledger.Event{Type: ledger.DecisionRequested, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decBytes},
		ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
	); err != nil {
		return err
	}
	return fmt.Errorf("%w: delegate=%s state=%s (%s)", ErrDelegateUnavailable, task.Delegate, cls.State, rawErr)
}

func (s *Service) escalateVerifierFailover(
	ctx context.Context,
	p pact.Pact,
	task pact.Task,
	verifierSlot int,
	failedVerifier, verifierFamily, producerFamily string,
	allowSameModel bool,
	excludeDelegates []string,
	cls telemetry.FailureClassification,
	rawErr string,
) error {
	refTag := "verifier:" + task.TaskID
	decID := fmt.Sprintf("dec_verifier_failover_%s_%s", p.CaseID, task.TaskID)
	fromHill := caseflow.GateChecking
	if verifierSlot == 2 {
		refTag = "verifier2:" + task.TaskID
		decID = fmt.Sprintf("dec_verifier2_failover_%s_%s", p.CaseID, task.TaskID)
	}
	st := telemetry.DelegateStatus{
		Delegate:     failedVerifier,
		ModelFamily:  verifierFamily,
		Zone:         task.Zone,
		State:        cls.State,
		ActiveCaseID: p.CaseID,
		ActiveTaskID: task.TaskID,
		ActiveSeatID: refTag,
		Quota:        telemetry.QuotaWindow{RemainingPct: -1},
		LastError:    rawErr,
		RecoveryHint: cls.RecoveryHint,
	}
	if cls.State == telemetry.StateQuotaExhausted {
		st.Quota.RemainingPct = 0
	}
	if err := s.RecordDelegateStatus(ctx, st); err != nil {
		return err
	}

	unhealthy := map[string]bool{failedVerifier: true}
	if fleet, fErr := s.ListDelegateStatuses(ctx, task.Zone); fErr == nil {
		for _, ds := range fleet {
			if ds.Zone == task.Zone && !ds.State.CanAcceptNewWork() {
				unhealthy[ds.Delegate] = true
			}
		}
	}
	for _, ex := range excludeDelegates {
		if ex != "" {
			unhealthy[ex] = true
		}
	}

	var candNames []string
	for name := range s.delegates {
		candNames = append(candNames, name)
	}
	slices.Sort(candNames)

	var opts []caseflow.DecisionOption
	recommended := "wait_for_reset"
	for _, name := range candNames {
		if unhealthy[name] {
			continue
		}
		cand := s.delegates[name]
		if !allowSameModel && cand.ModelFamily() != "" && cand.ModelFamily() == producerFamily {
			continue
		}
		optID := "failover_" + name
		prefix := ""
		if len(opts) == 0 {
			prefix = "(권장) "
			recommended = optID
		}
		opts = append(opts, caseflow.DecisionOption{
			OptionID:        optID,
			Label:           fmt.Sprintf("%s독립 검증 에이전트를 '%s' (%s)로 전환", prefix, name, cand.ModelFamily()),
			ExpectedOutcome: fmt.Sprintf("생산 담당 에이전트(%s) 라우팅은 유지하고 %s 검증 관문만 대체 검증기로 재개", task.Seat, task.TaskID),
			Risk:            "이종 모델 교차 검증 규칙 동일 적용",
		})
	}
	opts = append(opts, caseflow.DecisionOption{
		OptionID:        "wait_for_reset",
		Label:           "쿼터 리셋 또는 프로바이더 복구 시점까지 대기",
		ExpectedOutcome: "기존 검증기 배정 유지",
		Risk:            "리셋 시각까지 검증 관문 대기",
	})

	var approveOpts []string
	for _, o := range opts {
		if o.OptionID != "wait_for_reset" {
			approveOpts = append(approveOpts, o.OptionID)
		}
	}
	dec := caseflow.DecisionItem{
		DecisionID:     decID,
		RefID:          refTag,
		CaseID:         p.CaseID,
		Kind:           caseflow.KindDelegateFailover,
		BlockingCase:   true,
		Headline:       fmt.Sprintf("검증 에이전트 '%s' 가용 불가(%s) — 태스크 '%s' 검증기 전환 요청", failedVerifier, cls.State, task.TaskID),
		BlockingImpact: fmt.Sprintf("검증기 전환 또는 복구 전까지 %s 관문 대기 (생산 담당 에이전트 %s 라우팅 불변)", task.TaskID, task.Seat),
		TriedAndEvidence: []string{
			fmt.Sprintf("상태 분류: %s (%s)", cls.State, cls.RecoveryHint),
			fmt.Sprintf("원인 출력: %s", rawErr),
		},
		Options:        opts,
		ApproveOptions: approveOpts,
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: recommended,
	}
	decBytes, _ := json.Marshal(dec)
	mvBytes, _ := json.Marshal(hillMovedPayload{
		From: fromHill, To: caseflow.BlockedOnDecision, ResumeTarget: caseflow.CellRunning,
		Reason: fmt.Sprintf("verifier delegate %s entered %s", failedVerifier, cls.State),
	})
	if _, err := s.store.AppendCase(ctx, p.CaseID,
		ledger.Event{Type: ledger.DecisionRequested, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decBytes},
		ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
	); err != nil {
		return err
	}
	return fmt.Errorf("%w: verifier=%s state=%s (%s)", ErrDelegateUnavailable, failedVerifier, cls.State, rawErr)
}
