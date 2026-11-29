# NERV — 도메인/포트/어댑터 클래스 다이어그램

[↑ 프로젝트 README](../README.md) | [← 요구사항 정의서](REQUIREMENTS.md) | [← 아키텍처 명세](ARCHITECTURE.md) | [계약 스키마 →](CONTRACTS.md) | [웹 콘솔 설계 →](WEB_UI.md)

> **헥사고날 의존성 규칙.** 모든 화살표는 바깥 계층(`cmd`, `adapter`, `app`)에서 안쪽 순수 계층(`port`, `core`)을 향합니다. `internal/arch/arch_test.go`의 `TestHexagonalLayering`이 매 테스트 실행 시 역방향 임포트를 정적 검사로 차단합니다.

---

## 1. 코어 도메인 모델 클래스 다이어그램 (`internal/core/*`)

```mermaid
classDiagram
    class Zone {
        <<enumeration>>
        secure
        open
        +Valid() bool
    }

    class EndpointProfile {
        +String Name
        +Zone Zone
        +String BaseURL
        +bool ApprovedForSecure
        +String AuthEnv
        +String FallbackModel
    }

    class ArchetypeSpec {
        +ID ID
        +Zone DefaultZone
        +ToolPreset[] DefaultToolPresets
        +String[] NamespacePrefixes
        +String DefaultPlaybookID
    }

    class Seat {
        +String SeatID
        +ID ArchetypeID
        +Zone Zone
        +String RepoID
        +String EndpointProfile
        +String Delegate
        +String Model
        +ToolPreset[] ToolPresets
        +String[] AllowedNamespaces
        +CanPublishArtifact(uri) bool
    }

    class RoleDossier {
        +String SeatID
        +Zone Zone
        +int DreamRevision
        +Budgets Budgets
        +Maturity Maturity
        +Correction[] StandingCorrections
        +Principle[] SemanticPrinciples
        +Episode[] EpisodicBuffer
        +AddCorrection(c, declassified) error
        +RecordReflection(ep, declassified) error
        +Recall(taskContext) RecallBundle
        +ShouldTriggerDream() bool
        +ConsolidateDream(candidates, supersede) error
        +Prune(id) bool
    }

    class Case {
        +String ID
        +String Goal
        +Zone Zone
        +HillState State
        +HillState ResumeTarget
        +bool EvidenceSecured
        +Appetite Appetite
        +Map~String,DecisionItem~ Decisions
        +Admit() error
        +StartCoordinating() error
        +RecordSpend(mins, usd) HillState
        +RecordEvidence()
        +RequestDecision(d) error
        +ResolveDecision(id, pick, extMin, extUSD) error
        +DiscardIntegrating() error
    }

    class Pact {
        +int SchemaVersion
        +String PactID
        +int Revision
        +String CaseID
        +Zone Zone
        +DecisionNode[] Decisions
        +Task[] Tasks
        +Validate(p, runners, seats, tainted) String[]
        +ProjectForOpenTask(p, taskID) ProjectedTaskSpec
        +ComputeSHA256(p) String
    }

    class Feedback {
        +String FeedbackID
        +FeedbackChannel Channel
        +Zone OriginZone
        +bool ExternalSourced
        +String UntaintedVia
        +String LinkedIssueID
        +IsTainted() bool
    }

    class Issue {
        +String IssueID
        +String Title
        +Severity Severity
        +IssueStatus Status
        +Zone Zone
        +String[] FeedbackIDs
        +String ActiveCaseID
        +String TargetReleaseID
        +String ResolutionKind
        +bool ExternallyVerified
        +bool ExternallyClosed
    }

    class Release {
        +String ReleaseID
        +String Version
        +ReleaseState State
        +String FreezeDate
        +String ReleaseDate
        +String[] IncludedCases
        +String[] IncludedIssue
        +TestMilestone[] TestSchedule
        +DeploymentPlan Deployment
        +CheckReadiness(issues, resolvedDecisions) ReadinessReport
    }

    ArchetypeSpec "1" <-- "*" Seat : provisions
    Seat "1" *-- "1" RoleDossier : owns
    Seat "1" ..> "1" EndpointProfile : bound to
    Feedback "*" --> "0..1" Issue : aggregates into
    Issue "*" --> "0..1" Case : solved by
    Issue "*" --> "0..1" Release : ships in
    Case "1" --> "0..1" Pact : ratifies
```

---

## 2. 포트 및 어댑터 계층 구조 (`internal/port`, `internal/adapter`, `internal/app`)

```mermaid
classDiagram
    class Service {
        +OpenCase(ctx, id, goal, zone, min, cost) Case
        +InvestigateCase(ctx, req) InvestigateResult
        +SteerCase(ctx, req) SteerCaseResult
        +ListActiveRuns(caseID) ActiveRunInfo[]
        +ProvisionSeat(ctx, seat, profile) error
        +SwitchSeatRouting(ctx, seatID, zone, update) error
        +AskSeatDirectly(ctx, readerZone, seatID, sessionID, q) SeatInquiry
        +RecordFeedback(ctx, fb) error
        +OpenIssue(ctx, issue) error
        +AssignIssuesToCase(ctx, issueIDs, caseID) Issue[]
        +BundleIssuesIntoNewCase(ctx, issueIDs, caseID, goal, zone, min, cost) Case
        +CloseIssueWithAgentComment(ctx, req) CloseIssueResult
        +PlanRelease(ctx, rel) String
        +UpdateReleaseMilestone(ctx, relID, msID, status, art, waiveDec, actor) Release
        +DeployRelease(ctx, relID, actor) Release
        +RollbackRelease(ctx, relID, reason, actor) Release
        +ExportReleaseDeliverable(ctx, relID, outPath) ReadinessReport
        +RequestDeclassification(ctx, caseID, decID, src, sum) ScanReceipt
        +ApproveDeclassification(ctx, req) error
        +RatifyPact(ctx, pact, approver) String
        +RatifyPactWithDecision(ctx, pact, approver, decID) String
        +ExecutePact(ctx, pact, sha256, opts) ExecuteSummary
        +RunDreamConsolidation(ctx, seatID, zone, cands, sup) RoleDossier
        +OrderedInbox(ctx) DecisionItem[]
    }

    class LedgerStore {
        <<interface>>
        +AppendGlobal(ctx, zone, events) int64[]
        +ReadGlobal(ctx, readerZone, targetZone, fromSeq) Event[]
        +AppendCase(ctx, caseID, events) int64[]
        +ReadCase(ctx, caseID, fromSeq) Event[]
    }

    class ArtifactStore {
        <<interface>>
        +Publish(ctx, record) error
        +ListVisible(ctx, readerZone) ArtifactRecord[]
        +Lookup(ctx, readerZone, uri) ArtifactRecord
    }

    class CellProvider {
        <<interface>>
        +CreateWorkCell(ctx, caseID, taskID, zone, baseRef) Cell
        +CommitWorkCell(ctx, cell, msg) Cell
        +CreateVerifyCell(ctx, source) Cell
        +CreateIntegrationCell(ctx, caseID, branch) Cell
        +MergeIntoIntegration(ctx, integ, sha, msg) String
        +AdvanceBranch(ctx, branch, sha) error
        +TreeHash(ctx, dir) String
        +Cleanup(ctx, cell) error
    }

    class RunnerExecutor {
        <<interface>>
        +RunTaskChecks(ctx, cellPath, task) RunnerResult[]
    }

    class DelegateAdapter {
        <<interface>>
        +Name() String
        +ModelFamily() String
        +Probe(ctx) ProbeResult
        +Consult(ctx, req) RunOutput
        +Execute(ctx, req) RunOutput
        +Verify(ctx, req) RunOutput
        +Interrupt(ctx, runID) error
    }

    class JSONLStore {
        -String root
        -Mutex mu
    }

    class GitWorktreeProvider {
        -String repoRoot
        -String cellsRoot
    }

    class AllowlistExecutor {
        -Map~String,bool~ allowed
    }

    class CLIDelegate {
        -Config cfg
        -Map~String,activeProc~ procs
    }

    Service --> LedgerStore
    Service --> ArtifactStore
    Service --> CellProvider
    Service --> RunnerExecutor
    Service --> DelegateAdapter

    JSONLStore ..|> LedgerStore
    JSONLStore ..|> ArtifactStore
    GitWorktreeProvider ..|> CellProvider
    AllowlistExecutor ..|> RunnerExecutor
    CLIDelegate ..|> DelegateAdapter
```
