package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const inFlightLiveChatPrefix = "[운영자 실시간 대화 - reply_operator 도구로 현재 작업을 중단하지 않고 바로 답변할 수 있습니다]"

type dockContextPathKey struct{}

// WithDockContextPath binds the sanitized console path from which a dock inquiry originated
// so manual UI replay can verify target/screen consistency before re-applying form drafts.
func WithDockContextPath(ctx context.Context, path string) context.Context {
	clean := strings.TrimSpace(path)
	if len(clean) > 256 || !isSafeInternalGuidePath(clean) {
		return ctx
	}
	return context.WithValue(ctx, dockContextPathKey{}, clean)
}

func dockContextPathFrom(ctx context.Context) string {
	p, _ := ctx.Value(dockContextPathKey{}).(string)
	return p
}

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
	// Recheck the actual destination after the web layer's workspace lookup.
	// A secure reader can list open seats, but cannot send secure dock context to one.
	scope, _ := mcpCallerScopeFrom(ctx)
	if scope.WorkspaceID != "" && st.Zone != readerZone {
		return SeatInquiry{}, zone.ErrZoneWriteDownDenied
	}
	if rc, ok := routineRunContextFrom(ctx); ok {
		if err := s.prepareWorkSeat(rc.WorkspaceID, readerZone, st); err != nil {
			return SeatInquiry{}, err
		}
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
			if scope.WorkspaceID != "" && (active.WorkspaceID != scope.WorkspaceID || active.SessionID != sessID) {
				return SeatInquiry{}, zone.ErrZoneWriteDownDenied
			}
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

	if requestID != "" && st.Zone == zone.Secure {
		if note := s.takeDockDirective(scope.WorkspaceID, st.SeatID, sessID); note != "" {
			q = note + "\n\n" + q
		}
	}

	if err := s.adoptLegacySessionHome(st, sessID); err != nil {
		return SeatInquiry{}, err
	}
	loadTurns := sync.OnceValue(func() []SeatInquiry {
		var sessionTurns []SeatInquiry
		if st.Zone == zone.Secure && sessID != "default" {
			sessionTurns = append(sessionTurns, s.loadHarnessSessionTurns(ctx, st, sessID, 6)...)
		}
		priorTurns := s.seatHistory(st)
		for _, turn := range priorTurns {
			if turn.SessionID == sessID && (scope.WorkspaceID == "" || turn.WorkspaceID == scope.WorkspaceID) && isSubstantiveSessionTurn(turn) {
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
	instForTurn, markInstDelivered := s.scopedInstructions(st, sessID, scope.WorkspaceID, false)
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

	inqID := newRandomInquiryID("seat_" + st.SeatID)
	if rc, ok := routineRunContextFrom(ctx); ok && rc.captureSeat != nil {
		rc.captureOnce.Do(func() { rc.captureSeat(inqID, sessID, st.Delegate, st.Model) })
	}
	var cacheUsage *port.CacheUsage
	var tokensUsed int
	var answer, consultErrStr string
	var toolCalls []string
	var thinkingText string
	var timelineLines []string
	var uiCommands []UICommand
	var replayUICommands []UICommand
	var mcpChange *mcpChangeRecord
	var inquiryStatus string
	var cancelled bool
	var interrupted bool
	rc, routine := routineRunContextFrom(ctx)
	var diagnostic *RoutineDiagnostic
	var routineFailure error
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
				if errors.Is(dErr, port.ErrSeatWorkspaceBusy) {
					routineFailure = errors.New("작업 공간 사용 중 (workspace_busy)")
				} else {
					routineFailure = errors.New("작업 공간 준비 실패 (workspace_error)")
				}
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
					uiCmdCollector := uiCommandCollector{live: true,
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
					visibleQuestion := q
					if routine {
						visibleQuestion = rc.RunID
					}
					runCtx, finishRun := s.registerWorkTurn(ctx, st, sessID, ActiveRunInfo{
						WorkspaceID: scope.WorkspaceID, RequestID: requestID,
						RunID:          inqID,
						Mode:           "consult",
						RequestSummary: compactOneLineTitle(visibleQuestion, 140),
						Question:       s.redactObservabilityText(visibleQuestion),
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
						if !routine {
							s.UpdateActiveRunOutput(inqID, redacted+"\n")
						}
					}
					ctx = withUICommandCollector(runCtx, &uiCmdCollector)
					ctx = withMCPChangeCollector(ctx, &changeCol)
					ctx = port.WithPeerTools(ctx, func(ctx context.Context, method string, args json.RawMessage) (any, error) {
						res, handled, err := s.handleSystemMCP(ctx, st, method, args)
						if handled {
							if method == "nerv_ui_guide" {
								// Arguments include the operator's draft. Never log a preview.
								if err != nil {
									recordToolLine("[tool:fail] nerv_ui_guide")
								} else {
									recordToolLine("[tool] nerv_ui_guide")
								}
								return res, err
							}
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
						if !routine {
							s.UpdateActiveRunOutput(inqID, zone.RedactSecrets(chunk, secrets...))
						}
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
					req.OnOutput = func(chunk string) {
						captureOutput(chunk)
						if rc, ok := routineRunContextFrom(ctx); ok {
							rc.appendOutput(chunk, secrets...)
						}
					}
					out, cErr = s.roleTurn(ctx, st, sessID, prompt, func(ctx context.Context, prompt string) (port.RunOutput, error) {
						req.Prompt = prompt
						if seatEP != nil && seatEP.AuthMode == zone.AuthModeManagedCodex {
							return s.managedInquiry(ctx, scope.WorkspaceID, req)
						}
						if provider != nil {
							return del.Execute(ctx, port.ExecuteRequest{StartDir: st.StartDir, ResidentSession: true, RunID: inqID, CellPath: askDir, Zone: st.Zone, DirectPrompt: prompt, Task: pact.Task{Seat: st.SeatID, SessionID: sessID, Zone: st.Zone}, Endpoint: seatEP, Model: st.Model, OnOutput: req.OnOutput})
						} else {
							return del.Consult(ctx, req)
						}
					})
					tokensUsed = out.TokensUsed
					if routine && cErr == nil && strings.TrimSpace(out.Text) != "" {
						cErr = workResponseError(out.Text)
					}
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
					// Live commands must never be persisted into auto-executed UICommands.
					// Sanitized manual-replay commands are stored separately in ReplayUICommands.
					collectedCmds := uiCmdCollector.snapshot()
					for _, cmd := range collectedCmds {
						if cmd.CommandID == "" {
							uiCommands = append(uiCommands, cmd)
						}
					}
					replayUICommands = buildReplayUICommands(collectedCmds, secrets)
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
					switch {
					case errors.Is(cErr, errWorkQuota):
						routineFailure = errWorkQuota
					case epErr != nil && routine && st.Zone == zone.Open && st.Delegate == "codex":
						diagnostic = diagnoseRoutine(epErr.Error())
						if diagnostic.Code == "runtime_error" {
							diagnostic = diagnoseRoutine("codex_endpoint_missing")
						}
						routineFailure = diagnostic
					case epErr != nil:
						routineFailure = errors.New("엔드포인트 확인 실패 (endpoint_error)")
					case errors.Is(cErr, context.DeadlineExceeded):
						routineFailure = errors.New("응답 시간 초과 (timeout)")
					case errors.Is(cErr, port.ErrConsultMutatedTree):
						routineFailure = errors.New("작업 디렉터리 변조 감지 (security_alert)")
					default:
						if routine {
							diagnostic = diagnoseRoutine(cErr.Error())
							routineFailure = diagnostic
						}
					}
					if routine {
						consultErrStr = routineFailure.Error()
					}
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
						if routine {
							alertInq.Question = ""
							alertInq.Status = "failed"
						}
						_ = s.appendSeatInquiryRecord(alertInq)
						if routine {
							alertInq.routineFailure = routineFailure
							return alertInq, port.ErrConsultMutatedTree
						}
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
					routineFailure = errors.New("에이전트 응답이 비어 있습니다 (empty_response)")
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

	if routine && source == "runtime_unavailable" {
		if routineFailure == nil {
			routineFailure = errors.New("에이전트 실행기 미등록 (runtime_unavailable)")
		}
		if diagnostic == nil && !errors.Is(routineFailure, errWorkQuota) {
			diagnostic = knownRoutineFailure(routineFailure)
		}
		if diagnostic != nil {
			diagnostic.RunID, diagnostic.InquiryID = rc.RunID, inqID
			diagnostic.Runtime, diagnostic.Model = st.Delegate, st.Model
			diagnostic.RetryCount = rc.retryCount
			routineFailure = diagnostic
		}
		inquiryStatus = "failed"
		recordedDelegate = st.Delegate
		q, thinkingText = "", ""
		toolCalls, timelineLines, uiCommands, replayUICommands, mcpChange = nil, nil, nil, nil, nil
		consultErrStr = routineFailure.Error()
	}
	streamBlocks := buildInquiryStreamBlocks(timelineLines, answer)
	inq := SeatInquiry{
		Diagnostic:  diagnostic,
		WorkspaceID: scope.WorkspaceID, RequestID: requestID, RunID: inqID,
		Status:           inquiryStatus,
		TokensUsed:       tokensUsed,
		CacheUsage:       cacheUsage,
		InquiryID:        inqID,
		SeatID:           st.SeatID,
		SessionID:        sessID,
		Zone:             st.Zone,
		Delegate:         recordedDelegate,
		Question:         q,
		Answer:           answer,
		ToolCalls:        toolCalls,
		Thinking:         thinkingText,
		StreamBlocks:     streamBlocks,
		UICommands:       uiCommands,
		ReplayUICommands: replayUICommands,
		Source:           source,
		Error:            consultErrStr,
		AskedAt:          time.Now().Format(time.RFC3339),
	}
	if len(replayUICommands) > 0 {
		inq.ReplayContextPath = dockContextPathFrom(ctx)
	}
	if mcpChange != nil {
		inq.ChangeTarget = mcpChange.Target
		inq.ChangeSummary = mcpChange.Summary
		inq.ChangePath = mcpChange.Path
	}
	s.activeRunsMu.Lock()
	inq.ArchiveBytes = s.activeRuns[inqID].info.ArchiveBytes
	s.activeRunsMu.Unlock()
	if err := s.appendSeatInquiryRecord(inq); err != nil {
		if routine {
			inq.routineFailure = errors.New("질의 이력 저장 실패 (inquiry_store)")
			return inq, err
		}
		return SeatInquiry{}, err
	}
	if routine {
		inq.routineFailure = routineFailure
	}
	return inq, nil
}
