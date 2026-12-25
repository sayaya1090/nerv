package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const inFlightLiveChatPrefix = "[운영자 실시간 대화 - reply_operator 도구로 현재 작업을 중단하지 않고 바로 답변할 수 있습니다]"

func (s *Service) markRunHadInFlightChat(runID string) {
	id := strings.TrimSpace(runID)
	if s == nil || id == "" {
		return
	}
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	if s.inFlightChatRuns == nil {
		s.inFlightChatRuns = make(map[string]int)
	}
	s.inFlightChatRuns[id]++
}

func (s *Service) consumeRunInFlightChat(runID string) bool {
	id := strings.TrimSpace(runID)
	if s == nil || id == "" {
		return false
	}
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	if s.inFlightChatRuns == nil {
		return false
	}
	n := s.inFlightChatRuns[id]
	delete(s.inFlightChatRuns, id)
	return n > 0
}

func (s *Service) AskSeatDirectly(ctx context.Context, readerZone zone.Zone, seatID, sessionID, question string) (SeatInquiry, error) {
	return s.askSeat(ctx, readerZone, seatID, sessionID, question, "", "")
}

// SeatMatchesRemoteScope reports whether `st` is authorized to serve remote handoffs for `(z, scopeKey)`.
// It accepts either a legacy exact repository match (`st.RepoID == scopeKey`) or a configured workspace scope
// that explicitly contains `st.SeatID` (supporting non-repository/local-folder seats and multi-repo workspaces).
func (s *Service) SeatMatchesRemoteScope(st archetype.Seat, z zone.Zone, scopeKey string) bool {
	cleanScope := strings.TrimSpace(scopeKey)
	if cleanScope == "" || st.Zone != z {
		return false
	}
	if st.RepoID != "" && st.RepoID == cleanScope {
		return true
	}
	if ws, ok := s.Workspace(cleanScope); ok && slices.Contains(ws.Seats, st.SeatID) {
		return true
	}
	return false
}

// ConsultPublishedSeat checks the exact approved route against the seat used by this turn.
// ResolveHandoffWorkspaceID returns the workspace ID owning a remote handoff's local case
// (falling back to seat/project scope matching before the local case is created).
func (s *Service) ResolveHandoffWorkspaceID(ctx context.Context, _ zone.Zone, seatID, project, caseID string) string {
	if cid := strings.TrimSpace(caseID); cid != "" {
		if c, err := s.LoadCase(ctx, cid); err == nil && c != nil && strings.TrimSpace(c.WorkspaceID) != "" {
			return strings.TrimSpace(c.WorkspaceID)
		}
	}
	if sid := strings.TrimSpace(seatID); sid != "" {
		return s.resolveRemoteHandoffWorkspace(archetype.Seat{SeatID: sid}, project, "")
	}
	return ""
}

func (s *Service) resolveRemoteHandoffWorkspace(st archetype.Seat, project, workspaceHint string) string {
	cleanProj := strings.TrimSpace(project)
	if cleanProj != "" {
		if ws, ok := s.Workspace(cleanProj); ok && slices.Contains(ws.Seats, st.SeatID) {
			return ws.ID
		}
		var repoMatch string
		matches := 0
		for _, ws := range s.Workspaces() {
			if slices.Contains(ws.Seats, st.SeatID) && slices.Contains(ws.Repositories, cleanProj) {
				repoMatch = ws.ID
				matches++
			}
		}
		if matches == 1 {
			return repoMatch
		}
	}
	if hint := strings.TrimSpace(workspaceHint); hint != "" {
		if ws, ok := s.Workspace(hint); ok && slices.Contains(ws.Seats, st.SeatID) {
			return ws.ID
		}
	}
	return ""
}

func (s *Service) ConsultPublishedSeat(ctx context.Context, task port.RemoteRequest) (string, error) {
	if strings.TrimSpace(task.Project) == "" {
		return "", errors.New("missing remote project")
	}
	if !task.Zone.Valid() {
		return "", zone.ErrInvalidZone
	}
	seats, err := s.ListSeats(ctx, task.Zone)
	if err != nil {
		return "", err
	}
	cleanSeatID := strings.TrimSpace(task.Seat)
	st, exists := seats[cleanSeatID]
	if !exists || (task.Zone == zone.Open && st.Zone != zone.Open) {
		return "", fmt.Errorf("seat %q is not provisioned", cleanSeatID)
	}
	if s.IsSeatProvisionIncomplete(ctx, st.Zone, cleanSeatID) {
		return "", fmt.Errorf("%w: %s", ErrSeatProvisionIncomplete, cleanSeatID)
	}
	if !s.SeatMatchesRemoteScope(st, task.Zone, task.Project) {
		return "", errors.New("remote seat scope changed")
	}
	if task.Zone == zone.Open && s.declass != nil {
		if scan := s.declass.Scan(task.Request + "\n\n" + task.Expected); !scan.Passed {
			return "", fmt.Errorf("%w: remote request to open seat %q blocked by declassification scanner (%s)",
				zone.ErrZoneWriteDownDenied, st.SeatID, strings.Join(scan.Findings, "; "))
		}
	}

	meta := port.RemoteHandoffContextFrom(ctx)
	wsID := s.resolveRemoteHandoffWorkspace(st, task.Project, meta.WorkspaceHint)
	sessID := normalizePeerWorkKey("remote-"+task.ID, meta.Node, st.SeatID, task.Project)

	goalSnippet := strings.Join(strings.Fields(strings.TrimSpace(task.Request)), " ")
	if len([]rune(goalSnippet)) > 64 {
		goalSnippet = string([]rune(goalSnippet)[:64]) + "…"
	}
	originLabel := strings.TrimSpace(meta.Node)
	if originLabel == "" {
		originLabel = strings.TrimSpace(task.Project)
	}
	goal := fmt.Sprintf("[원격 요청] %s (%s)", goalSnippet, originLabel)

	var details strings.Builder
	details.WriteString("## 원격 노드 협업 요청 (읽기 전용)\n")
	if meta.Node != "" {
		fmt.Fprintf(&details, "- 요청 노드: `%s`\n", meta.Node)
	}
	if task.Parent != "" {
		fmt.Fprintf(&details, "- 원격 상위 케이스: `%s`\n", task.Parent)
	}
	fmt.Fprintf(&details, "- 핸드오프 ID: `%s`\n", task.ID)
	fmt.Fprintf(&details, "- 공유 스코프: `%s`\n", task.Project)
	details.WriteString("\n### 요청 내용\n")
	details.WriteString(strings.TrimSpace(task.Request))
	if exp := strings.TrimSpace(task.Expected); exp != "" {
		details.WriteString("\n\n### 기대 결과\n")
		details.WriteString(exp)
	}
	details.WriteString("\n\n### 수행 규약\n")
	details.WriteString("- 본 케이스는 원격 노드에서 승인된 **읽기 전용 협업 케이스**입니다. 저장소 파일을 수정하거나 커밋/PR을 만들지 마세요.\n")
	details.WriteString("- 최종 답변에 요청자가 검토·반출할 수 있도록 근거와 결과를 명확히 정리해 주세요.\n")

	vc, err := s.OpenCaseWithOptions(ctx, OpenCaseOptions{
		AutoGenerateID:  true,
		WorkspaceID:     wsID,
		Zone:            task.Zone,
		Goal:            goal,
		Details:         details.String(),
		AssignedSeat:    st.SeatID,
		AssignedSession: sessID,
		MaxMinutes:      30,
		MaxCostUSD:      3.0,
		RemoteHandoff: &caseflow.RemoteHandoffRef{
			Node:       meta.Node,
			HandoffID:  task.ID,
			ParentCase: task.Parent,
			Project:    task.Project,
		},
	})
	if err != nil {
		return "", err
	}
	if meta.OnCaseCreated != nil {
		meta.OnCaseCreated(vc.ID)
	}

	if s.cells != nil && len(s.delegates) > 0 {
		res, sErr := s.SolveCaseAutonomously(ctx, AutonomousSolveRequest{
			CaseID:    vc.ID,
			SeatID:    st.SeatID,
			SessionID: sessID,
		})
		if sErr != nil {
			return "", sErr
		}
		out := strings.TrimSpace(res.Output)
		if out == "" {
			return "", errors.New("remote agent consultation returned empty output")
		}
		return out, nil
	}

	// Fallback when no cell provider is configured (e.g., lightweight unit tests or non-repo nodes).
	fallbackRunID := fmt.Sprintf("%s-remote-%x", vc.ID, time.Now().UTC().UnixNano())
	fallbackPrompt := task.Request + "\n\n" + task.Expected
	fallbackCtx, finishFallback := s.registerActiveRun(ctx, ActiveRunInfo{
		WorkspaceID:    wsID,
		RunID:          fallbackRunID,
		CaseID:         vc.ID,
		TaskID:         "uphill_consult",
		SeatID:         st.SeatID,
		SessionID:      sessID,
		Delegate:       st.Delegate,
		Zone:           effectiveVisibilityZone(vc.Zone, st.Zone),
		Mode:           "investigate",
		RequestSummary: task.Request,
		RequestPrompt:  fallbackPrompt,
	})
	answer, err := s.askSeat(fallbackCtx, task.Zone, task.Seat, sessID, fallbackPrompt, task.Project, "")
	outStatus := "completed"
	outText := strings.TrimSpace(answer.Answer)
	if err != nil {
		outStatus = "failed"
		if outText == "" {
			outText = err.Error()
		}
	} else if answer.Source != "delegate_consult" || answer.Error != "" {
		outStatus = "failed"
		if outText == "" {
			outText = firstNonEmptyStr(answer.Error, "remote agent consultation failed")
		}
	}
	_ = s.RecordCaseAgentOutput(vc.Zone, CaseAgentOutputEntry{
		RunID:          fallbackRunID,
		CaseID:         vc.ID,
		TaskID:         "uphill_consult",
		SeatID:         st.SeatID,
		SessionID:      sessID,
		Delegate:       firstNonEmptyStr(answer.Delegate, st.Delegate),
		Zone:           st.Zone,
		Mode:           "investigate",
		Status:         outStatus,
		RequestSummary: task.Request,
		RequestPrompt:  fallbackPrompt,
		Excerpt:        outText,
		CacheUsage:     answer.CacheUsage,
	})
	finishFallback()
	if err != nil {
		return "", err
	}
	if answer.Source != "delegate_consult" || answer.Error != "" {
		return "", errors.New("remote agent consultation failed")
	}
	return answer.Answer, nil
}

// AskSeatFromDock correlates a browser's pending message with live output and its final inquiry.
func (s *Service) AskSeatFromDock(ctx context.Context, readerZone zone.Zone, seatID, sessionID, question, requestID string) (SeatInquiry, error) {
	return s.askSeat(ctx, readerZone, seatID, sessionID, question, "", requestID)
}

func (s *Service) askSeat(ctx context.Context, readerZone zone.Zone, seatID, sessionID, question, project, requestID string) (SeatInquiry, error) {
	if !readerZone.Valid() {
		return SeatInquiry{}, zone.ErrInvalidZone
	}
	cleanSeatID := strings.TrimSpace(seatID)
	q := strings.TrimSpace(question)
	if cleanSeatID == "" || q == "" {
		return SeatInquiry{}, errors.New("seat_id and question are required")
	}
	explicitSessProvided := strings.TrimSpace(sessionID) != ""
	sessID, err := normalizeSeatSessionID(sessionID)
	if err != nil {
		return SeatInquiry{}, err
	}

	seats, err := s.ListSeats(ctx, readerZone)
	if err != nil {
		return SeatInquiry{}, err
	}
	st, exists := seats[cleanSeatID]
	if !exists || (readerZone == zone.Open && st.Zone != zone.Open) {
		return SeatInquiry{}, fmt.Errorf("seat %q is not provisioned", cleanSeatID)
	}
	if s.IsSeatProvisionIncomplete(ctx, st.Zone, cleanSeatID) {
		return SeatInquiry{}, fmt.Errorf("%w: %s", ErrSeatProvisionIncomplete, cleanSeatID)
	}
	if project != "" && !s.SeatMatchesRemoteScope(st, readerZone, project) {
		return SeatInquiry{}, errors.New("remote seat scope changed")
	}
	if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
		return SeatInquiry{}, err
	}
	if st.Zone == zone.Open && s.declass != nil {
		if scan := s.declass.Scan(q); !scan.Passed {
			return SeatInquiry{}, fmt.Errorf("%w: outbound question to open seat %q blocked by declassification scanner (%s)",
				zone.ErrZoneWriteDownDenied, st.SeatID, strings.Join(scan.Findings, "; "))
		}
	}

	// When an active case run is currently executing on this same seat/session, route browser
	// Agent Dock messages via SteerInFlight (falling back to turn-boundary steering nudge)
	// instead of blocking on ErrSeatWorkspaceBusy until the case turn ends.
	if requestID != "" {
		if active, ok := s.findActiveCaseRunForSession(st.Zone, st.SeatID, sessID); ok {
			scope, _ := mcpCallerScopeFrom(ctx)
			targetSess := strings.TrimSpace(active.SessionID)
			if targetSess == "" {
				targetSess = sessID
			}
			inFlightDirective := inFlightLiveChatPrefix + "\n" + q
			if runID, sendErr := s.tryInFlightSteer(ctx, active.CaseID, active.RunID, st.SeatID, targetSess, inFlightDirective); sendErr == nil || errors.Is(sendErr, port.ErrInFlightSteerUnconfirmed) {
				s.markRunHadInFlightChat(runID)
				inq := SeatInquiry{
					WorkspaceID: scope.WorkspaceID,
					RequestID:   requestID,
					RunID:       runID,
					InquiryID:   newRandomInquiryID("chat_" + st.SeatID),
					SeatID:      st.SeatID,
					SessionID:   targetSess,
					Zone:        st.Zone,
					Delegate:    st.Delegate,
					Question:    q,
					Answer:      "실행 중인 세션에 메시지를 전달했습니다. 에이전트가 작업을 이어가며 reply_operator로 바로 답변합니다.",
					Source:      "in_flight_chat",
					Status:      "completed",
					AskedAt:     time.Now().Format(time.RFC3339),
				}
				if sendErr != nil {
					inq.Status = "unconfirmed"
					inq.Answer = "하네스에 전송했으며 수신 확인이 지연되고 있습니다."
				}
				_ = s.appendSeatInquiryRecord(inq)
				s.notifyRuntimeChange(st.Zone)
				return inq, nil
			}
			if _, steerErr := s.SteerCase(ctx, SteerCaseRequest{
				queueOnly: true,
				CaseID:    active.CaseID,
				SeatID:    st.SeatID,
				SessionID: targetSess,
				RunID:     active.RunID,
				Action:    "nudge",
				Directive: inFlightDirective,
			}); steerErr == nil {
				inq := SeatInquiry{
					WorkspaceID: scope.WorkspaceID,
					RequestID:   requestID,
					RunID:       active.RunID,
					InquiryID:   newRandomInquiryID("chat_" + st.SeatID),
					SeatID:      st.SeatID,
					SessionID:   targetSess,
					Zone:        st.Zone,
					Delegate:    st.Delegate,
					Question:    q,
					Answer:      "현재 실행 중인 턴 완료 후 다음 턴에 바로 반영됩니다.",
					Source:      "steering_queued",
					Status:      "completed",
					AskedAt:     time.Now().Format(time.RFC3339),
				}
				_ = s.appendSeatInquiryRecord(inq)
				s.notifyRuntimeChange(st.Zone)
				return inq, nil
			}
		}
	}

	// A seat can share one writable checkout across its private conversations.
	// Wait before reading history or acquiring that checkout, keeping the authenticated
	// session and prompt of each request. Case nudges use a separate execution path.
	if requestID != "" {
		slot, _ := s.dockTurns.LoadOrStore(st.SeatID, make(chan struct{}, 1))
		turn := slot.(chan struct{})
		select {
		case turn <- struct{}{}:
			defer func() { <-turn }()
		case <-ctx.Done():
			return SeatInquiry{}, ctx.Err()
		}
		if err := ctx.Err(); err != nil {
			return SeatInquiry{}, err
		}
	}

	if !explicitSessProvided {
		sessID = s.PreferredSeatSessionForSeat(ctx, st)
	}

	loadTurns := sync.OnceValue(func() []SeatInquiry {
		var sessionTurns []SeatInquiry
		if st.Zone == zone.Secure && sessID != "default" {
			sessionTurns = append(sessionTurns, s.LoadHarnessSessionTurns(st, sessID, 6)...)
		}
		priorTurns := s.readSeatInquiriesForSeat(st.Zone, st.SeatID)
		for _, turn := range priorTurns {
			if turn.SessionID == sessID && isSubstantiveSessionTurn(turn) {
				sessionTurns = append(sessionTurns, turn)
			}
		}
		if len(sessionTurns) > 6 {
			sessionTurns = sessionTurns[len(sessionTurns)-6:]
		}

		return sessionTurns
	})
	var contextSections []string
	onboardingForTurn, markOnboardingDelivered := s.nervOnboardingForTurn(st, sessID, false)
	if onboardingForTurn != "" {
		contextSections = append(contextSections, onboardingForTurn)
	}
	instForTurn, markInstDelivered := s.seatInstructionsForTurn(st, sessID, false)
	if instForTurn != "" {
		contextSections = append(contextSections, instForTurn)
	}
	if caseCtx := s.buildLinkedCaseContextForSession(ctx, st, sessID); caseCtx != "" {
		contextSections = append(contextSections, caseCtx)
	}
	hasNativeBinding := s.hasPersistedNativeConsultSession(st, sessID)
	var fallbackTurnBlock string
	if !hasNativeBinding {
		var turnLines []string
		for _, pt := range loadTurns() {
			turnLines = append(turnLines, "Q: "+pt.Question)
			turnLines = append(turnLines, "A: "+pt.Answer)
		}
		if len(turnLines) > 0 {
			fallbackTurnBlock = trimUTF8Tail(strings.Join(turnLines, "\n"), 12*1024)
		}
	}

	scope, _ := mcpCallerScopeFrom(ctx)
	inqID := newRandomInquiryID("seat_" + st.SeatID)
	var cacheUsage *port.CacheUsage
	var answer, consultErrStr string
	var toolCalls []string
	var thinkingText string
	var timelineLines []string
	var uiCommands []UICommand
	var mcpChange *mcpChangeRecord
	var inquiryStatus string
	var cancelled bool
	var interrupted bool
	source := "runtime_unavailable"
	recordedDelegate := "coordinator"

	if len(s.delegates) > 0 {
		if del, hasDel := s.delegates[st.Delegate]; hasDel {
			provider := s.writableSessionProvider(st)
			askDir, repoLabel, cleanupDir, dErr := s.preparePersistentSeatSessionWorkspace(ctx, st, sessID, inqID)
			// A case or another NERV process may own this checkout. An explicit
			// private message waits for its lease without disturbing the case.
			for delay := 100 * time.Millisecond; requestID != "" && errors.Is(dErr, port.ErrSeatWorkspaceBusy); delay = min(delay*2, time.Second) {
				select {
				case <-ctx.Done():
					return SeatInquiry{}, ctx.Err()
				case <-time.After(delay):
					askDir, repoLabel, cleanupDir, dErr = s.preparePersistentSeatSessionWorkspace(ctx, st, sessID, inqID)
				}
			}
			if dErr != nil {
				consultErrStr = dErr.Error()
			} else {
				defer cleanupDir()
				stagedHostSess, syncBackHostSess := s.StageExistingHarnessSession(ctx, st, sessID, askDir)
				appendingExistingSession := stagedHostSess || hasNativeBinding || s.hasPersistedNativeConsultSession(st, sessID)
				turnSections := slices.Clone(contextSections)
				if !appendingExistingSession && fallbackTurnBlock != "" {
					turnSections = append(turnSections, fallbackTurnBlock)
				}
				prompt := q
				if len(turnSections) > 0 {
					prompt = strings.Join(turnSections, "\n\n") + "\n\n" + q
				}
				seatEP, epErr := s.resolveSeatEndpoint(st.Zone, st.EndpointProfile)
				var out port.RunOutput
				var cErr error
				if epErr != nil {
					cErr = epErr
				} else {
					req := port.ConsultRequest{
						StartDir:                    st.StartDir,
						RunID:                       inqID,
						SeatID:                      st.SeatID,
						SessionID:                   sessID,
						Workdir:                     askDir,
						Zone:                        st.Zone,
						Prompt:                      prompt,
						Endpoint:                    seatEP,
						Model:                       st.Model,
						ConsultWritableRelPaths:     slices.Clone(st.ConsultWritablePaths),
						SkipTreeHashWhenOSSandboxed: repoLabel != "",
					}
					uiCmdCollector := uiCommandCollector{
						onAdd: func(seq int, cmds []UICommand) {
							s.emitUIGuide(UIGuideEvent{
								Zone:        st.Zone,
								WorkspaceID: scope.WorkspaceID,
								SeatID:      st.SeatID,
								SessionID:   sessID,
								InquiryID:   inqID,
								RequestID:   requestID,
								GuideSeq:    seq,
								Commands:    cmds,
							})
						},
					}
					var changeCol mcpChangeCollector
					var toolMu sync.Mutex
					var toolBuf strings.Builder
					var capturedTools []string
					var capturedThinking []string
					var capturedTimeline []string
					secrets := s.collectRuntimeSecretLiterals()
					runCtx, finishRun := s.registerActiveRun(ctx, ActiveRunInfo{
						WorkspaceID: scope.WorkspaceID, RequestID: requestID,
						RunID:          inqID,
						SeatID:         st.SeatID,
						SessionID:      sessID,
						Delegate:       st.Delegate,
						Zone:           st.Zone,
						Mode:           "consult",
						RequestSummary: compactOneLineTitle(q, 140),
						Question:       s.redactObservabilityText(q),
					})
					defer finishRun()
					recordToolLine := func(line string) {
						redacted := zone.RedactSecrets(line, secrets...)
						toolMu.Lock()
						if len(capturedTools) < 64 {
							capturedTools = append(capturedTools, redacted)
						}
						if len(capturedTimeline) < 600 {
							capturedTimeline = append(capturedTimeline, redacted)
						}
						toolMu.Unlock()
						s.UpdateActiveRunOutput(inqID, redacted+"\n")
					}
					ctx = withUICommandCollector(runCtx, &uiCmdCollector)
					ctx = withMCPChangeCollector(ctx, &changeCol)
					ctx = port.WithPeerTools(ctx, func(ctx context.Context, method string, args json.RawMessage) (any, error) {
						res, handled, err := s.handleSystemMCP(ctx, st, method, args)
						if handled {
							argPreview := strings.TrimSpace(string(args))
							if len(argPreview) > 160 {
								argPreview = argPreview[:159] + "…"
							}
							if err != nil {
								recordToolLine(fmt.Sprintf("[tool:fail] %s %s => %s", method, argPreview, err.Error()))
							} else {
								resPreview := ""
								if rb, mErr := json.Marshal(res); mErr == nil && len(rb) > 0 {
									resPreview = strings.TrimSpace(string(rb))
									if len(resPreview) > 180 {
										resPreview = resPreview[:179] + "…"
									}
								}
								if resPreview != "" {
									recordToolLine(fmt.Sprintf("[tool] %s %s => %s", method, argPreview, resPreview))
								} else {
									recordToolLine(fmt.Sprintf("[tool] %s %s", method, argPreview))
								}
							}
							return res, err
						}
						if method == "seat_instructions" {
							recordToolLine("[tool] seat_instructions")
							return s.seatInstructions(ctx, st)
						}
						if method == "case_history" {
							recordToolLine("[tool] case_history")
							if wsScope, _, scoped := s.mcpScopedWorkspace(ctx); scoped {
								return s.workspaceCaseHistory(ctx, st, args, wsScope.ID)
							}
							return s.caseHistory(ctx, st, args)
						}
						if method == "team_roles" {
							recordToolLine("[tool] team_roles")
							if _, _, scoped := s.mcpScopedWorkspace(ctx); scoped {
								return TeamRoles{}, nil
							}
							return s.TeamRoles(st.Zone)
						}
						if method == "list_peers" || method == "request_work" {
							return nil, errors.New("peer assignments require a case: 원격/동료 작업 위임(list_peers/request_work)은 케이스 실행 컨텍스트에서만 가능합니다. 해당 케이스 화면에서 실행·재개하거나 케이스 지시(steer)를 통해 요청해 주세요.")
						}
						return nil, errors.New("peer assignments require a case")
					})
					captureOutput := func(chunk string) {
						if chunk == "" {
							return
						}
						s.UpdateActiveRunOutput(inqID, zone.RedactSecrets(chunk, secrets...))
						toolMu.Lock()
						defer toolMu.Unlock()
						toolBuf.WriteString(chunk)
						for {
							cur := toolBuf.String()
							nl := strings.IndexByte(cur, '\n')
							if nl < 0 {
								break
							}
							rawLine := cur[:nl]
							line := strings.TrimSpace(rawLine)
							toolBuf.Reset()
							toolBuf.WriteString(cur[nl+1:])
							redactedRaw := zone.RedactSecrets(strings.TrimRight(rawLine, "\r"), secrets...)
							if len(capturedTimeline) < 600 {
								capturedTimeline = append(capturedTimeline, redactedRaw)
							}
							if len(capturedTools) < 64 && (strings.HasPrefix(line, "[tool] ") || strings.HasPrefix(line, "[cmd] ") || strings.HasPrefix(line, "[tool:fail] ")) {
								capturedTools = append(capturedTools, zone.RedactSecrets(line, secrets...))
							} else if strings.HasPrefix(line, "[thinking] ") && len(capturedThinking) < 120 {
								capturedThinking = append(capturedThinking, zone.RedactSecrets(strings.TrimPrefix(line, "[thinking] "), secrets...))
							}
						}
					}
					req.OnOutput = captureOutput
					out, cErr = s.roleTurn(ctx, st, sessID, prompt, func(ctx context.Context, prompt string) (port.RunOutput, error) {
						req.Prompt = prompt
						if provider != nil {
							return del.Execute(ctx, port.ExecuteRequest{StartDir: st.StartDir, ResidentSession: true, RunID: inqID, CellPath: askDir, Zone: st.Zone, DirectPrompt: prompt, Task: pact.Task{Seat: st.SeatID, SessionID: sessID, Zone: st.Zone}, Endpoint: seatEP, Model: st.Model, OnOutput: captureOutput})
						} else {
							return del.Consult(ctx, req)
						}
					})
					if errors.Is(cErr, context.Canceled) || errors.Is(runCtx.Err(), context.Canceled) {
						if s.isRunUserCancelled(inqID) {
							cancelled = true
						} else {
							interrupted = true
						}
					}
					toolMu.Lock()
					if tail := strings.TrimSpace(toolBuf.String()); tail != "" {
						redactedTail := zone.RedactSecrets(tail, secrets...)
						if len(capturedTimeline) < 600 {
							capturedTimeline = append(capturedTimeline, redactedTail)
						}
						if len(capturedTools) < 64 && (strings.HasPrefix(tail, "[tool] ") || strings.HasPrefix(tail, "[cmd] ") || strings.HasPrefix(tail, "[tool:fail] ")) {
							capturedTools = append(capturedTools, redactedTail)
						}
					}
					toolCalls = append([]string(nil), capturedTools...)
					timelineLines = append([]string(nil), capturedTimeline...)
					if len(capturedThinking) > 0 {
						thinkingText = strings.Join(capturedThinking, "\n")
					}
					uiCommands = uiCmdCollector.snapshot()
					mcpChange = changeCol.snapshot()
					toolMu.Unlock()
				}
				if cancelled {
					inquiryStatus = "cancelled"
					source = "cancelled"
					recordedDelegate = st.Delegate
					consultErrStr = ""
					if partial := strings.TrimSpace(out.Text); partial != "" {
						answer = partial + "\n\n(사용자에 의해 실행이 중단되었습니다.)"
					} else {
						answer = "사용자에 의해 실행이 중단되었습니다."
					}
				} else if interrupted {
					inquiryStatus = "interrupted"
					source = "interrupted"
					recordedDelegate = st.Delegate
					consultErrStr = ""
					if partial := strings.TrimSpace(out.Text); partial != "" {
						answer = partial + "\n\n(서버 재시작 또는 연결 끊김으로 응답이 중단되었습니다. 다시 요청해 주세요.)"
					} else {
						answer = "서버 재시작 또는 연결 끊김으로 응답이 중단되었습니다. 다시 요청해 주세요."
					}
				} else if cErr != nil {
					consultErrStr = cErr.Error()
					if errors.Is(cErr, port.ErrConsultMutatedTree) {
						alertInq := SeatInquiry{
							WorkspaceID: scope.WorkspaceID, RequestID: requestID, RunID: inqID,
							InquiryID: inqID,
							SeatID:    st.SeatID,
							SessionID: sessID,
							Zone:      st.Zone,
							Delegate:  st.Delegate,
							Question:  q,
							Answer:    "보안 경보: 읽기 전용 좌석 질의 중 작업 디렉터리 변조가 감지되어 응답을 폐기했습니다.",
							Source:    "security_alert",
							Error:     consultErrStr,
							AskedAt:   time.Now().Format(time.RFC3339),
						}
						_ = s.appendSeatInquiryRecord(alertInq)
						return SeatInquiry{}, fmt.Errorf("%w: %v", port.ErrConsultMutatedTree, cErr)
					}
				} else if strings.TrimSpace(out.Text) != "" {
					if syncBackHostSess != nil {
						syncBackHostSess()
					}
					markOnboardingDelivered()
					markInstDelivered()
					cacheUsage = out.CacheUsage
					answer = strings.TrimSpace(out.Text)
					source = "delegate_consult"
					recordedDelegate = st.Delegate
				} else {
					consultErrStr = fmt.Sprintf("%s returned an empty response", st.Delegate)
				}
			}
		}
	}

	if answer == "" {
		source, recordedDelegate = "runtime_unavailable", "coordinator"
		if consultErrStr == "" {
			answer = "에이전트 응답 없음. 런타임 연결 또는 실행 결과를 확인하세요."
		} else {
			answer = "에이전트 응답 없음."
		}
	}

	streamBlocks := buildInquiryStreamBlocks(timelineLines, answer)
	inq := SeatInquiry{
		WorkspaceID: scope.WorkspaceID, RequestID: requestID, RunID: inqID,
		Status:       inquiryStatus,
		CacheUsage:   cacheUsage,
		InquiryID:    inqID,
		SeatID:       st.SeatID,
		SessionID:    sessID,
		Zone:         st.Zone,
		Delegate:     recordedDelegate,
		Question:     q,
		Answer:       answer,
		ToolCalls:    toolCalls,
		Thinking:     thinkingText,
		StreamBlocks: streamBlocks,
		UICommands:   uiCommands,
		Source:       source,
		Error:        consultErrStr,
		AskedAt:      time.Now().Format(time.RFC3339),
	}
	if mcpChange != nil {
		inq.ChangeTarget = mcpChange.Target
		inq.ChangeSummary = mcpChange.Summary
		inq.ChangePath = mcpChange.Path
	}
	if err := s.appendSeatInquiryRecord(inq); err != nil {
		return SeatInquiry{}, err
	}
	return inq, nil
}

// CancelSeatRunRequest identifies active direct/dock consultation run(s) on a Seat to interrupt.
type CancelSeatRunRequest struct {
	SeatID                string
	RunID                 string
	RequestID             string
	SessionID             string
	WorkspaceID           string
	AllowedPrivateSession string
}

// CancelSeatRunResult reports which direct/dock runs were interrupted on a Seat.
type CancelSeatRunResult struct {
	SeatID           string   `json:"seat_id"`
	CancelledRunIDs  []string `json:"cancelled_run_ids"`
	InterruptedCount int      `json:"interrupted_count"`
}

// CancelSeatRun interrupts active non-case consultation run(s) on a Seat, respecting zone, workspace,
// and per-user private dock session boundaries, and waits briefly for cleanup confirmation.
func (s *Service) CancelSeatRun(ctx context.Context, readerZone zone.Zone, req CancelSeatRunRequest) (CancelSeatRunResult, error) {
	if !readerZone.Valid() {
		return CancelSeatRunResult{}, zone.ErrInvalidZone
	}
	cleanSeatID := strings.TrimSpace(req.SeatID)
	if cleanSeatID == "" {
		return CancelSeatRunResult{}, errors.New("seat_id is required")
	}
	seats, err := s.ListSeats(ctx, readerZone)
	if err != nil {
		return CancelSeatRunResult{}, err
	}
	st, exists := seats[cleanSeatID]
	if !exists || (readerZone == zone.Open && st.Zone != zone.Open) {
		return CancelSeatRunResult{}, fmt.Errorf("seat %q is not provisioned", cleanSeatID)
	}
	if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
		return CancelSeatRunResult{}, err
	}

	targetRunID := strings.TrimSpace(req.RunID)
	targetReqID := strings.TrimSpace(req.RequestID)
	targetSessID := strings.TrimSpace(req.SessionID)
	wsID := strings.TrimSpace(req.WorkspaceID)
	allowedPrivate := strings.TrimSpace(req.AllowedPrivateSession)

	matches := func(info ActiveRunInfo) bool {
		if info.SeatID != st.SeatID || info.CaseID != "" || info.Zone != st.Zone {
			return false
		}
		if wsID != "" && info.WorkspaceID != wsID {
			return false
		}
		if strings.HasPrefix(info.SessionID, "dock-u-") && allowedPrivate != "" && info.SessionID != allowedPrivate {
			return false
		}
		if targetRunID != "" {
			return info.RunID == targetRunID
		}
		if targetReqID != "" {
			return info.RequestID == targetReqID
		}
		if targetSessID != "" {
			return info.SessionID == targetSessID
		}
		return true
	}

	var toStopLocal []activeRunEntry
	cancelledSet := make(map[string]struct{})
	var cancelledIDs []string

	s.activeRunsMu.Lock()
	for runKey, ent := range s.activeRuns {
		if matches(ent.info) {
			ent.userCancelled = true
			s.activeRuns[runKey] = ent
			toStopLocal = append(toStopLocal, ent)
			if _, seen := cancelledSet[ent.info.RunID]; !seen {
				cancelledSet[ent.info.RunID] = struct{}{}
				cancelledIDs = append(cancelledIDs, ent.info.RunID)
			}
		}
	}
	s.activeRunsMu.Unlock()

	var directInterruptErr error
	var confirmLocalIDs []string
	for _, ent := range toStopLocal {
		confirmLocalIDs = append(confirmLocalIDs, ent.info.RunID)
		ent.cancel()
		if len(s.delegates) > 0 && ent.info.Delegate != "" && ent.info.Delegate != "coordinator" {
			if del, ok := s.delegates[ent.info.Delegate]; ok && del != nil {
				intCtx, intCancel := context.WithTimeout(ctx, delegateInterruptCallTimeout)
				iErr := del.Interrupt(intCtx, ent.info.RunID)
				intCancel()
				if iErr != nil && !strings.Contains(strings.ToLower(iErr.Error()), "not found") {
					directInterruptErr = iErr
				}
			}
		}
	}

	var confirmFiles []string
	for _, rec := range s.readCrossProcessActiveRuns() {
		if rec.OwnerID == s.instanceID || !matches(rec.ActiveRunInfo) {
			continue
		}
		_, runFile, cancelFile := s.activeRunPaths(rec.RunID)
		if cancelFile == "" {
			continue
		}
		if err := os.WriteFile(cancelFile, []byte("interrupt\n"), 0o600); err != nil {
			return CancelSeatRunResult{}, fmt.Errorf("signal active run %s: %w", rec.RunID, err)
		}
		if _, seen := cancelledSet[rec.RunID]; !seen {
			cancelledSet[rec.RunID] = struct{}{}
			cancelledIDs = append(cancelledIDs, rec.RunID)
		}
		if runFile != "" {
			confirmFiles = append(confirmFiles, runFile)
		}
	}

	if len(confirmLocalIDs) > 0 || len(confirmFiles) > 0 {
		deadline := time.Now().Add(5 * time.Second)
		for {
			allCleared := true
			if len(confirmLocalIDs) > 0 {
				s.activeRunsMu.Lock()
				for _, lid := range confirmLocalIDs {
					if _, still := s.activeRuns[lid]; still {
						allCleared = false
						break
					}
				}
				s.activeRunsMu.Unlock()
			}
			if allCleared {
				for _, rf := range confirmFiles {
					if _, statErr := os.Stat(rf); !errors.Is(statErr, os.ErrNotExist) {
						allCleared = false
						break
					}
				}
			}
			if allCleared {
				break
			}
			if time.Now().After(deadline) {
				if directInterruptErr != nil {
					return CancelSeatRunResult{}, fmt.Errorf("%w: seat %s still has running consultation (%v)", ErrInterruptUnconfirmed, st.SeatID, directInterruptErr)
				}
				return CancelSeatRunResult{}, fmt.Errorf("%w: seat %s still has running consultation", ErrInterruptUnconfirmed, st.SeatID)
			}
			select {
			case <-ctx.Done():
				return CancelSeatRunResult{}, ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}

	slices.Sort(cancelledIDs)
	return CancelSeatRunResult{
		SeatID:           st.SeatID,
		CancelledRunIDs:  cancelledIDs,
		InterruptedCount: len(cancelledIDs),
	}, nil
}

// RestartSeatRequest identifies a Seat whose resident worker process(es) should be restarted
// without deleting conversation transcripts, memory/dossier, seat instructions, or role knowledge.
type RestartSeatRequest struct {
	SeatID string    `json:"seat_id"`
	Zone   zone.Zone `json:"zone,omitempty"`
}

// RestartSeatResult reports the outcome of restarting a Seat's resident worker process(es).
type RestartSeatResult struct {
	Restarted      bool      `json:"restarted"`
	SeatID         string    `json:"seat_id"`
	Zone           zone.Zone `json:"zone"`
	Delegate       string    `json:"delegate"`
	CancelledRuns  []string  `json:"cancelled_runs,omitempty"`
	StoppedWorkers int       `json:"stopped_workers"`
}

// RestartSeat cancels any active runs on the target Seat, terminates its resident worker process(es)
// bound to the seat's session home so the next turn starts a fresh worker, and clears cached
// short-lived OAuth tokens so fresh host credentials are re-staged immediately on the next turn.
// Conversation history, dossier memory, instructions, and role knowledge are preserved.
func (s *Service) RestartSeat(ctx context.Context, readerZone zone.Zone, req RestartSeatRequest) (RestartSeatResult, error) {
	if !readerZone.Valid() {
		return RestartSeatResult{}, zone.ErrInvalidZone
	}
	cleanSeatID := strings.TrimSpace(req.SeatID)
	if cleanSeatID == "" {
		return RestartSeatResult{}, errors.New("seat_id is required")
	}
	lookupZone := readerZone
	if req.Zone != "" {
		if !req.Zone.Valid() {
			return RestartSeatResult{}, zone.ErrInvalidZone
		}
		if readerZone == zone.Open && req.Zone == zone.Secure {
			return RestartSeatResult{}, zone.ErrZoneWriteDownDenied
		}
		lookupZone = req.Zone
	}
	seats, err := s.ListSeats(ctx, lookupZone)
	if err != nil {
		return RestartSeatResult{}, err
	}
	st, exists := seats[cleanSeatID]
	if !exists || (readerZone == zone.Open && st.Zone != zone.Open) {
		return RestartSeatResult{}, fmt.Errorf("seat %q is not provisioned", cleanSeatID)
	}
	if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
		return RestartSeatResult{}, err
	}

	// 1. Cancel any active runs (consultations, cases, peer handoffs) currently executing on this seat.
	var toStopLocal []activeRunEntry
	cancelledSet := make(map[string]struct{})
	var cancelledIDs []string

	s.activeRunsMu.Lock()
	for runKey, ent := range s.activeRuns {
		if ent.info.SeatID == st.SeatID && ent.info.Zone == st.Zone {
			ent.userCancelled = true
			s.activeRuns[runKey] = ent
			toStopLocal = append(toStopLocal, ent)
			if _, seen := cancelledSet[ent.info.RunID]; !seen {
				cancelledSet[ent.info.RunID] = struct{}{}
				cancelledIDs = append(cancelledIDs, ent.info.RunID)
			}
		}
	}
	s.activeRunsMu.Unlock()

	var confirmLocalIDs []string
	for _, ent := range toStopLocal {
		confirmLocalIDs = append(confirmLocalIDs, ent.info.RunID)
		ent.cancel()
		if len(s.delegates) > 0 && ent.info.Delegate != "" && ent.info.Delegate != "coordinator" {
			if del, ok := s.delegates[ent.info.Delegate]; ok && del != nil {
				intCtx, intCancel := context.WithTimeout(ctx, delegateInterruptCallTimeout)
				_ = del.Interrupt(intCtx, ent.info.RunID)
				intCancel()
			}
		}
	}

	var confirmFiles []string
	for _, rec := range s.readCrossProcessActiveRuns() {
		if rec.OwnerID == s.instanceID || rec.SeatID != st.SeatID || rec.Zone != st.Zone {
			continue
		}
		_, runFile, cancelFile := s.activeRunPaths(rec.RunID)
		if cancelFile == "" {
			continue
		}
		if err := os.WriteFile(cancelFile, []byte("interrupt\n"), 0o600); err == nil {
			if _, seen := cancelledSet[rec.RunID]; !seen {
				cancelledSet[rec.RunID] = struct{}{}
				cancelledIDs = append(cancelledIDs, rec.RunID)
			}
			if runFile != "" {
				confirmFiles = append(confirmFiles, runFile)
			}
		}
	}

	if len(confirmLocalIDs) > 0 || len(confirmFiles) > 0 {
		deadline := time.Now().Add(3 * time.Second)
		for {
			allCleared := true
			s.activeRunsMu.Lock()
			for _, id := range confirmLocalIDs {
				if _, still := s.activeRuns[id]; still {
					allCleared = false
					break
				}
			}
			s.activeRunsMu.Unlock()
			if allCleared {
				for _, rf := range confirmFiles {
					if _, statErr := os.Stat(rf); statErr == nil {
						allCleared = false
						break
					}
				}
			}
			if allCleared || time.Now().After(deadline) {
				break
			}
			select {
			case <-ctx.Done():
				return RestartSeatResult{}, ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}

	// 2. Stop resident worker process(es) bound to this seat's session home directory,
	// and clear cached short-lived OAuth credentials so the next turn re-stages fresh tokens.
	seatHomeDir := s.resolveSeatSessionHomeDir(st)
	stoppedWorkers := 0
	seenDelegates := make(map[port.DelegateAdapter]bool, len(s.delegates))
	for name, d := range s.delegates {
		if d == nil || seenDelegates[d] {
			continue
		}
		seenDelegates[d] = true
		if seatHomeDir != "" {
			if closer, ok := d.(interface{ CloseWorkersForHome(string) int }); ok {
				stoppedWorkers += closer.CloseWorkersForHome(seatHomeDir)
			}
		}
		if strings.EqualFold(name, st.Delegate) {
			if resetter, ok := d.(interface{ ResetOAuthCache() }); ok {
				resetter.ResetOAuthCache()
			}
		}
	}

	slices.Sort(cancelledIDs)
	return RestartSeatResult{
		Restarted:      true,
		SeatID:         st.SeatID,
		Zone:           st.Zone,
		Delegate:       st.Delegate,
		CancelledRuns:  cancelledIDs,
		StoppedWorkers: stoppedWorkers,
	}, nil
}

// ListSeatInquiries returns direct consultation transcripts keyed by SeatID for all Seats visible to readerZone.
func (s *Service) ListSeatInquiries(ctx context.Context, readerZone zone.Zone) (map[string][]SeatInquiry, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	return s.SeatInquiriesForRuns(ctx, readerZone, s.ListActiveRuns(readerZone))
}

// SeatInquiriesForRuns projects history against the same live snapshot returned to the dock.
func (s *Service) SeatInquiriesForRuns(ctx context.Context, readerZone zone.Zone, active []ActiveRunInfo) (map[string][]SeatInquiry, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	seats, err := s.ListSeats(ctx, readerZone)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]SeatInquiry)
	for seatID, st := range seats {
		if readerZone == zone.Open && st.Zone != zone.Open {
			continue
		}
		turns := s.readSeatInquiriesForSeat(st.Zone, seatID)
		if len(turns) > 0 {
			out[seatID] = turns
		}
	}
	// Case work is projected from the same run and output records used by the case view.
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, err
	}
	appendCaseTurn := func(t SeatInquiry) {
		if _, ok := seats[t.SeatID]; !ok {
			return
		}
		if t.SessionID == "" {
			t.SessionID = "default"
		}
		t.Source = "case_work"
		out[t.SeatID] = append(out[t.SeatID], t)
	}
	for _, id := range ids {
		c, events, e := s.LoadCaseWithEvents(ctx, id)
		if e != nil {
			return nil, e
		}
		if zone.CanFlowDirect(c.Zone, readerZone) {
			for _, p := range CasePeerWork(events) {
				source := p.To
				if p.Node != "" {
					source = p.Node + "/" + p.To
				} else {
					inq := SeatInquiry{
						WorkspaceID: c.WorkspaceID,
						CaseID:      firstNonEmptyStr(p.ChildCase, id),
						InquiryID:   p.ID,
						RunID:       p.ID,
						AskedAt:     p.UpdatedAt,
						Zone:        c.Zone,
						SeatID:      p.To,
						SessionID:   p.ToSession,
						Question:    p.Request + "\n" + p.Expected,
						Answer:      p.Result,
						Status:      p.Status,
					}
					if p.Status == "running" {
						if ar, ok := activePeerRunFor(active, p.ID); ok {
							inq.RunID = ar.RunID
							inq.Delegate = firstNonEmptyStr(ar.Delegate, inq.Delegate)
							inq.CacheUsage = ar.CacheUsage
							live := firstNonEmptyStr(ar.LatestOutput, ar.OutputHeadline)
							if note := strings.TrimSpace(ar.CompactionNote); note != "" {
								if live != "" {
									live += "\n" + note
								} else {
									live = note
								}
							}
							if live != "" {
								inq.Answer = live
							}
							if inq.AskedAt == "" {
								inq.AskedAt = ar.StartedAt
							}
						}
					}
					appendCaseTurn(inq)
				}
				if p.Status == "delivering" || p.Status == "delivered" {
					appendCaseTurn(SeatInquiry{WorkspaceID: c.WorkspaceID, CaseID: id, InquiryID: p.ID + "-reply", RunID: p.ID + "-reply", AskedAt: p.UpdatedAt, Zone: c.Zone, SeatID: p.From, SessionID: p.FromSession, Question: source + " → " + p.From, Answer: p.Result, Status: p.Status})
				}
			}
		}
		for _, note := range s.CaseSteeringForLoaded(c, readerZone) {
			if note.Action == "nudge" && note.SeatID != "" && note.SessionID != "" && zone.CanFlowDirect(note.Zone, readerZone) {
				appendCaseTurn(SeatInquiry{WorkspaceID: c.WorkspaceID, CaseID: id, InquiryID: note.SteerID,
					Zone: note.Zone, SeatID: note.SeatID, SessionID: note.SessionID, AskedAt: note.CreatedAt,
					Question: note.Directive, SteeringStatus: firstNonEmptyStr(note.DeliveryStatus, SteeringStatusRegistered)})
			}
		}
		for _, r := range s.CaseAgentOutputsForLoaded(c, readerZone, active) {
			appendCaseTurn(SeatInquiry{WorkspaceID: c.WorkspaceID, OutputID: r.OutputID, CacheUsage: r.CacheUsage, CaseID: c.ID, RunID: r.RunID, Status: r.Status, InquiryID: "case_" + firstNonEmptyStr(r.RunID, r.OutputID), Zone: r.Zone, SeatID: r.SeatID, SessionID: r.SessionID, Delegate: r.Delegate, AskedAt: r.CreatedAt, Question: firstNonEmptyStr(r.RequestSummary, r.RequestPrompt), Answer: firstNonEmptyStr(r.Excerpt, r.Headline)})
		}
	}
	for _, r := range active {
		if r.Mode == "peer" || r.CaseID == "" {
			continue
		} // Projected from the handoff ledger above.
		appendCaseTurn(SeatInquiry{WorkspaceID: r.WorkspaceID, CaseID: r.CaseID, RunID: r.RunID, Status: "running", InquiryID: "case_" + r.RunID, Zone: r.Zone, SeatID: r.SeatID, SessionID: r.SessionID, Delegate: r.Delegate, AskedAt: r.StartedAt, Question: firstNonEmptyStr(r.RequestSummary, r.RequestPrompt), Answer: firstNonEmptyStr(r.LatestOutput, r.OutputHeadline)})
	}
	for _, turns := range out {
		slices.SortStableFunc(turns, func(a, b SeatInquiry) int {
			ta, _ := time.Parse(time.RFC3339Nano, a.AskedAt)
			tb, _ := time.Parse(time.RFC3339Nano, b.AskedAt)
			return ta.Compare(tb)
		})
	}
	return out, nil
}

func activePeerRunFor(active []ActiveRunInfo, peerID string) (ActiveRunInfo, bool) {
	var best ActiveRunInfo
	found := false
	prefix := peerID + "-n"
	for _, r := range active {
		if r.Mode != "peer" {
			continue
		}
		if r.RunID != peerID && r.TaskID != peerID && !strings.HasPrefix(r.RunID, prefix) {
			continue
		}
		if !found || r.StartedAt >= best.StartedAt {
			best = r
			found = true
		}
	}
	return best, found
}

func sanitizeSeatFilename(seatID string) string {
	base := filepath.Base(strings.TrimSpace(seatID))
	base = strings.ReplaceAll(base, "..", "_")
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "unknown_seat"
	}
	return base
}

func (s *Service) seatInquiryFilePath(z zone.Zone, seatID string) string {
	return filepath.Join(s.stateRoot, "seat-inquiries", string(z), sanitizeSeatFilename(seatID)+".jsonl")
}

func (s *Service) appendSeatInquiryRecord(inq SeatInquiry) error {
	inq.Question = s.redactObservabilityText(inq.Question)
	inq.Answer = s.redactObservabilityText(inq.Answer)
	inq.Error = s.redactObservabilityText(inq.Error)

	var err error
	func() {
		s.inquiryMu.Lock()
		defer s.inquiryMu.Unlock()

		memKey := string(inq.Zone) + "/" + inq.SeatID
		if s.stateRoot == "" {
			s.memSeatInquiries[memKey] = append(s.memSeatInquiries[memKey], inq)
			return
		}
		p := s.seatInquiryFilePath(inq.Zone, inq.SeatID)
		if err = os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return
		}
		var line []byte
		line, err = json.Marshal(inq)
		if err != nil {
			return
		}
		var f *os.File
		f, err = os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return
		}
		defer f.Close()
		if _, err = f.Write(append(line, '\n')); err != nil {
			return
		}
		err = f.Sync()
	}()
	if err != nil {
		return err
	}
	s.notifyRuntimeChange(inq.Zone)
	return nil
}

func (s *Service) readSeatInquiriesForSeat(z zone.Zone, seatID string) []SeatInquiry {
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()

	memKey := string(z) + "/" + seatID
	if s.stateRoot == "" {
		return slices.Clone(s.memSeatInquiries[memKey])
	}
	p := s.seatInquiryFilePath(z, seatID)
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()

	var out []SeatInquiry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var item SeatInquiry
		if json.Unmarshal([]byte(line), &item) == nil && item.SeatID != "" {
			out = append(out, item)
		}
	}
	return out
}

func buildInquiryStreamBlocks(timeline []string, finalAnswer string) []InquiryStreamBlock {
	if len(timeline) == 0 {
		return nil
	}
	var blocks []InquiryStreamBlock
	curKind := ""
	var curBuf []string
	flush := func() {
		if curKind == "" || len(curBuf) == 0 {
			curKind = ""
			curBuf = nil
			return
		}
		switch curKind {
		case "tool":
			blocks = append(blocks, InquiryStreamBlock{Kind: "tool", Lines: slices.Clone(curBuf)})
		case "thinking":
			if joined := strings.TrimSpace(strings.Join(curBuf, "\n")); joined != "" {
				blocks = append(blocks, InquiryStreamBlock{Kind: "thinking", Text: joined})
			}
		case "text":
			if joined := strings.TrimSpace(strings.Join(curBuf, "\n")); joined != "" {
				blocks = append(blocks, InquiryStreamBlock{Kind: "text", Text: joined})
			}
		}
		curKind = ""
		curBuf = nil
	}
	for _, rawLine := range timeline {
		trimmed := strings.TrimSpace(rawLine)
		switch {
		case strings.HasPrefix(trimmed, "[tool] "), strings.HasPrefix(trimmed, "[tool:start] "), strings.HasPrefix(trimmed, "[tool:done] "), strings.HasPrefix(trimmed, "[tool:fail] "), strings.HasPrefix(trimmed, "[cmd] "):
			if curKind != "tool" {
				flush()
				curKind = "tool"
			}
			if len(curBuf) == 0 || curBuf[len(curBuf)-1] != trimmed {
				curBuf = append(curBuf, trimmed)
			}
		case strings.HasPrefix(trimmed, "[harness] "), strings.HasPrefix(trimmed, "[council] "), strings.HasPrefix(trimmed, "[council/"), strings.HasPrefix(trimmed, "[permission] "), strings.HasPrefix(trimmed, "[warning] "), strings.HasPrefix(trimmed, "[note] "):
			flush()
			tag := "harness"
			text := trimmed
			if closeIdx := strings.IndexByte(trimmed, ']'); closeIdx > 1 {
				tag = trimmed[1:closeIdx]
				text = strings.TrimSpace(trimmed[closeIdx+1:])
			}
			if text != "" {
				blocks = append(blocks, InquiryStreamBlock{Kind: "harness", Tag: tag, Text: text})
			}
		case strings.HasPrefix(trimmed, "[thinking] "):
			tLine := strings.TrimPrefix(trimmed, "[thinking] ")
			if curKind != "thinking" {
				flush()
				curKind = "thinking"
			}
			curBuf = append(curBuf, tLine)
		default:
			if trimmed == "" && curKind != "text" {
				continue
			}
			if curKind != "text" {
				flush()
				curKind = "text"
			}
			curBuf = append(curBuf, rawLine)
		}
	}
	flush()

	hasStructured := false
	hasText := false
	lastTextIdx := -1
	for i, b := range blocks {
		if b.Kind == "tool" || b.Kind == "harness" {
			hasStructured = true
		} else if b.Kind == "text" {
			hasText = true
			lastTextIdx = i
		}
	}
	// Only persist stream_blocks when tools/harness interventions and text are interleaved (or multiple blocks exist),
	// keeping simple text-only inquiries compact.
	if !hasStructured {
		return nil
	}
	cleanAnswer := strings.TrimSpace(finalAnswer)
	if cleanAnswer != "" {
		if !hasText {
			blocks = append(blocks, InquiryStreamBlock{Kind: "text", Text: cleanAnswer})
		} else if lastTextIdx >= 0 {
			lastTxt := strings.TrimSpace(blocks[lastTextIdx].Text)
			// If the final answer wasn't streamed at the end (e.g. only intermediate text before last tool),
			// append it as the final text block.
			if lastTextIdx < len(blocks)-1 && !strings.HasSuffix(lastTxt, cleanAnswer) && !strings.Contains(cleanAnswer, lastTxt) {
				blocks = append(blocks, InquiryStreamBlock{Kind: "text", Text: cleanAnswer})
			}
		}
	}
	return blocks
}
