package web

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httputil"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
)

// authState encapsulates authentication tokens, OIDC/user store state,
// and DNS-rebinding Host allowlists for Server.
type authState struct {
	oidcFile             string
	envOIDC              bool
	users                *nodeUsers
	secureToken          string
	openToken            string
	allowedHosts         map[string]bool
	explicitAllowedHosts map[string]bool
}

// sseHub encapsulates SSE/WebSocket subscriber limits, active counts,
// and live stream hub state for Server.
type sseHub struct {
	maxSSEClients int32
	activeSSE     atomic.Int32
	subMu         sync.Mutex
	stream        *streamHub
}

func newSSEHub(maxClients int, ticketTTL time.Duration) sseHub {
	if maxClients <= 0 {
		maxClients = 16
	}
	return sseHub{
		maxSSEClients: int32(maxClients),
		stream:        newStreamHub(ticketTTL),
	}
}

// releaseWatcher encapsulates CI workflow watch tracking and external
// release PR/CI cache state for Server.
type releaseWatcher struct {
	mergePreviews   sync.Map
	ciWatchMu       sync.Mutex
	ciWatching      map[string]bool
	releaseExtCache *releaseExternalCache
}

func newReleaseWatcher(cacheTTL time.Duration) releaseWatcher {
	return releaseWatcher{
		ciWatching:      make(map[string]bool),
		releaseExtCache: newReleaseExternalCache(cacheTTL),
	}
}

// setupState encapsulates Jenkins-style initial bootstrap token and setup-mode state.
type setupState struct {
	setupMu        sync.Mutex
	setupStateDir  string
	setupToken     string
	setupTokenFile string
	setupRequired  bool
}

// caseExecManager encapsulates case execution queues, decision resolution mutex,
// idempotency keys, and background goroutine lifecycle for Server.
type caseExecManager struct {
	resolveMu   sync.Mutex
	caseIdemMu  sync.Mutex
	caseIdem    map[string]caseIdemEntry
	caseExecMu  sync.Mutex
	caseRunning map[string]caseExecutionKind
	seatRunning map[string]string
	seatQueues  map[string][]*queuedCaseSolve
	caseQueued  map[string]string
	bgCtx       context.Context
	bgCancel    context.CancelFunc
	bgWG        sync.WaitGroup
}

func newCaseExecManager(bgCtx context.Context, bgCancel context.CancelFunc) caseExecManager {
	return caseExecManager{
		caseRunning: make(map[string]caseExecutionKind),
		seatRunning: make(map[string]string),
		seatQueues:  make(map[string][]*queuedCaseSolve),
		caseQueued:  make(map[string]string),
		bgCtx:       bgCtx,
		bgCancel:    bgCancel,
	}
}

// clusterState encapsulates peer node catalog, workspace metadata sync,
// and cluster upgrade coordination state for Server.
type clusterState struct {
	nodeCatalog          *nodecatalog.Catalog
	peerPairClient       *http.Client
	wsMetaMu             sync.Mutex
	wsMetaState          map[string]nodecatalog.WorkspaceMetaSnapshot
	upgradeMgr           *nodecatalog.ClusterUpgradeManager
	peerUpgradeApplyOpts *nodecatalog.PeerApplyOptions
}

// routingState encapsulates subpath/virtual-host reverse proxies and static console assets.
type routingState struct {
	basePath    string
	proxyRoutes []subpathProxyRoute
	hostRoutes  map[string]*httputil.ReverseProxy
	staticRoot  string
	staticFS    fs.FS
}
