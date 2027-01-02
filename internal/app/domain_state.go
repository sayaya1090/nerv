package app

import (
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// peerRuntimeState encapsulates remote peer catalog references, async resume tracking,
// and peer dependency locking boundaries.
type peerRuntimeState struct {
	remotePeers          port.RemotePeers
	remoteResumeFn       func(caseID, seatID, sessionID string)
	remoteResumeNowFn    func() time.Time
	pendingRemoteResumes map[string]pendingRemoteResume
	remoteResumeInFlight map[string]bool
	peerMu               sync.Mutex
	peerDependencies     map[string]map[string]int
}

// archiveRegistryState owns in-memory archive caches guarded by archiveMu.
type archiveRegistryState struct {
	archiveMu             sync.Mutex
	memCaseArchives       map[string]CaseArchiveMeta
	caseArchiveLoaded     map[string]bool
	memReleaseArchives    map[string]ReleaseArchiveMeta
	releaseArchiveLoaded  map[string]bool
	memIssueArchives      map[string]IssueArchiveMeta
	issueArchiveLoaded    map[string]bool
	memFeedbackArchives   map[string]FeedbackArchiveMeta
	feedbackArchiveLoaded map[string]bool
}

func newArchiveRegistryState() archiveRegistryState {
	return archiveRegistryState{
		memCaseArchives:       make(map[string]CaseArchiveMeta),
		caseArchiveLoaded:     make(map[string]bool),
		memReleaseArchives:    make(map[string]ReleaseArchiveMeta),
		releaseArchiveLoaded:  make(map[string]bool),
		memIssueArchives:      make(map[string]IssueArchiveMeta),
		issueArchiveLoaded:    make(map[string]bool),
		memFeedbackArchives:   make(map[string]FeedbackArchiveMeta),
		feedbackArchiveLoaded: make(map[string]bool),
	}
}

// caseRuntimeState owns active execution tracking, seat inquiries, steering loops,
// resident sessions, and consult locks.
type caseRuntimeState struct {
	inquiryMu           sync.Mutex
	inflightInquiries   map[string]int
	inFlightChatRuns    map[string]int
	dockTurns           sync.Map // provisioned seat ID -> chan struct{}
	memSeatInquiries    map[string][]SeatInquiry
	memCaseSteering     map[string][]CaseSteeringEntry
	completedSteerRuns  map[string]string
	activeSteeringLoops map[string]struct{}
	memCaseOutputs      map[string][]CaseAgentOutputEntry
	memCaseSteps        map[string][]CaseStep
	consultLocksMu      sync.Mutex
	consultLocks        map[string]*sync.Mutex
	memSecureIssueCases map[string]string
	activeRunDiskMu     sync.Mutex
	activeRunsMu        sync.Mutex
	dockDirectives      map[dockDirectiveKey]dockDirective // guarded by activeRunsMu
	activeRuns          map[string]activeRunEntry
	residentSessions    map[residentSessionKey]int
	residentDirs        map[residentSessionKey]string
	residentStates      map[residentSessionKey]string
	residentRevision    map[zone.Zone]uint64
}

func newCaseRuntimeState() caseRuntimeState {
	return caseRuntimeState{
		inflightInquiries:   make(map[string]int),
		inFlightChatRuns:    make(map[string]int),
		memSeatInquiries:    make(map[string][]SeatInquiry),
		memCaseSteering:     make(map[string][]CaseSteeringEntry),
		completedSteerRuns:  make(map[string]string),
		activeSteeringLoops: make(map[string]struct{}),
		memCaseOutputs:      make(map[string][]CaseAgentOutputEntry),
		memCaseSteps:        make(map[string][]CaseStep),
		consultLocks:        make(map[string]*sync.Mutex),
		memSecureIssueCases: make(map[string]string),
		activeRuns:          make(map[string]activeRunEntry),
	}
}

// securityAndCacheState owns evidence tokens, webhook replay/idempotency caches,
// and harness session metadata caches.
type securityAndCacheState struct {
	evidenceMu         sync.Mutex
	memEvidenceTokens  map[string]storedEvidenceToken
	memWebhookNonces   map[string]webhookReplayEntry
	memWebhookCaseIdem map[string]webhookCaseIdemEntry
	harnessSessMu      sync.Mutex
	harnessFileCache   map[string]cachedHarnessFileMeta
	harnessListCache   map[string]cachedHarnessSessionList
	projCache          ledgerProjectionCache
}

func newSecurityAndCacheState() securityAndCacheState {
	return securityAndCacheState{
		memEvidenceTokens:  make(map[string]storedEvidenceToken),
		memWebhookNonces:   make(map[string]webhookReplayEntry),
		memWebhookCaseIdem: make(map[string]webhookCaseIdemEntry),
		harnessFileCache:   make(map[string]cachedHarnessFileMeta),
		harnessListCache:   make(map[string]cachedHarnessSessionList),
	}
}

// connectorState encapsulates external connector registrations, sync locks,
// backfill watermarks, and zone-scoped issue caches.
type connectorState struct {
	connectorRevision uint64
	connectors        map[string]port.ExternalConnector
	backfillMu        sync.Mutex
	backfillAfter     map[string]string
	syncingMu         sync.Mutex
	syncingConnectors map[string]zone.Zone
	issueCacheMu      sync.Mutex
	issueCache        map[zone.Zone]*zoneIssueCache
}

// RemergeKind identifies what kind of PR merge should be retried once a delegated
// conflict-resolution case_solve finishes pushing its branch.
type RemergeKind string

const (
	RemergeKindReleasePRs   RemergeKind = "release_prs"
	RemergeKindBackMerge    RemergeKind = "back_merge"
	RemergeKindForwardMerge RemergeKind = "forward_merge"
)

// PendingReleaseRemerge records a release waiting to automatically retry PR merge
// once a delegated PR conflict resolution case_solve finishes pushing its branch.
type PendingReleaseRemerge struct {
	Kind            RemergeKind
	ReleaseID       string
	TargetReleaseID string
	Connector       string
	PRNumber        int
	HeadBranch      string
	BaseBranch      string
	MergeMethod     delivery.PRMergeMethod
	ActorID         string
}

// releaseState encapsulates serialization mutexes for release mutations,
// hub artifact publishing, automated issue-to-case proposals, and conflict re-merge tracking.
type releaseState struct {
	promotionLocks      sync.Map // release ID -> chan struct{}
	backMergeActive     sync.Map
	triageMu            sync.Mutex
	verificationMu      sync.Mutex
	releaseMu           sync.Mutex
	releaseCloseMu      sync.Mutex
	hubPublishMu        sync.Mutex
	proposalMu          sync.Mutex
	splitMu             sync.Mutex
	splitResume         sync.Once
	splitPending        sync.Map // source ID -> pending durable decision
	defectMu            sync.Mutex
	issueProposalMu     sync.Mutex // serialize connector writes with proposal commit and admission
	conflictRetryMu     sync.Mutex
	conflictRetryCounts map[string]int
	pendingRemerges     map[string]PendingReleaseRemerge
}

// seatRuntimeState encapsulates live interactive question channels,
// runtime/UI-guide notification hooks, and specialized session statistics.
type seatRuntimeState struct {
	liveQuestions       sync.Map // decision ID -> *liveQuestion
	runtimeNotifyMu     sync.Mutex
	runtimeNotifyHooks  []func(zone.Zone)
	uiGuideHooks        []func(UIGuideEvent)
	guidePending        sync.Map // command ID -> chan GuideResult
	pluginGuideMu       sync.RWMutex
	pluginGuideProvider PluginGuideProvider
	pluginGuideAudit    []PluginGuideAuditRecord
	specializedStats    port.SpecializedSessionStatsProvider
}
