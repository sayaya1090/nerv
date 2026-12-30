package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"flag"
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/workdir"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/engine"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/adapter/peermcp"
	"github.com/sayaya1090/nerv/internal/adapter/pluginruntime"
	"github.com/sayaya1090/nerv/internal/adapter/sessionstore"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/adapter/webcred"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/port"
	"github.com/sayaya1090/nerv/internal/soak"
)

var (
	buildVersion = "dev"
	buildCommit  = "none"
	buildDate    = "unknown"
)

func localBuildVersionInfo() nodecatalog.NodeVersionInfo {
	ver := strings.TrimSpace(buildVersion)
	if ver == "" {
		ver = "dev"
	}
	commit := strings.TrimSpace(buildCommit)
	if commit == "none" {
		commit = ""
	}
	return nodecatalog.NodeVersionInfo{
		Version:         ver,
		CommitSHA:       commit,
		ProtocolVersion: nodecatalog.DefaultProtocolVersion,
		ReleaseChannel:  "stable",
		OS:              runtime.GOOS,
		Arch:            runtime.GOARCH,
		IsDevBuild:      nodecatalog.IsDevVersion(ver),
	}
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == pluginruntime.WorkerArg {
		os.Exit(pluginruntime.Worker())
	}
	startupExePath, _ := os.Executable()
	if len(os.Args) == 3 && os.Args[1] == "peer-mcp" {
		if err := peermcp.Relay(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	showVersion := flag.Bool("version", false, "print nerv-web build version and exit")
	addr := flag.String("addr", "127.0.0.1:18180", "loopback listen address (127.0.0.1:<port> or [::1]:<port>)")
	unixSock := flag.String("unix", "", "optional 0600 Unix domain socket path (replaces TCP listener when set)")
	allowNonLoopback := flag.Bool("allow-non-loopback", false, "explicit opt-in to bind non-loopback interfaces")
	allowHosts := flag.String("allow-hosts", "", "comma-separated additional allowed Host/Origin hostnames for HTTPS or reverse proxies (default $NERV_WEB_ALLOW_HOSTS)")
	basePath := flag.String("base-path", "", "optional URL subpath prefix for multi-instance routing, e.g. /magi (default $NERV_WEB_BASE_PATH)")
	var routeFlags multiFlag
	flag.Var(&routeFlags, "route", "repeatable sibling subpath route (/other=http://127.0.0.1:18181, default $NERV_WEB_ROUTES comma-separated)")
	var vhostFlags multiFlag
	flag.Var(&vhostFlags, "vhost", "repeatable virtual-host domain route (codemate.sayaya.dev=http://127.0.0.1:18181, default $NERV_WEB_VHOSTS comma-separated)")
	tlsCert := flag.String("tls-cert", "", "optional PEM certificate chain path to serve native HTTPS with automatic renewal reload (TLS 1.2+, default $NERV_WEB_TLS_CERT)")
	tlsKey := flag.String("tls-key", "", "optional PEM private key path to serve native HTTPS (default $NERV_WEB_TLS_KEY)")
	staticRoot := flag.String("static", "", "optional compiled GWT console directory on disk (overrides embedded console when explicitly set)")
	dataDir := flag.String("state", "", "state directory (default $NERV_DATA_DIR or .nerv/state)")
	cfgFlag := flag.String("config", "", "path to nerv.toml (default $NERV_CONFIG or ./nerv.toml)")
	repoRoot := flag.String("repo", "", "optional repository root for isolated execution cells (when -enable-execution is set)")
	enableExecution := flag.Bool("enable-execution", false, "opt-in to wire isolated Work/Verify/Integration Cell execution on nerv-web")
	disableDelegates := flag.Bool("disable-delegates", false, "disable live read-only Consult delegates for /api/decisions/ask")
	peerConfig := flag.String("node-catalog", "", "optional JSON configuration for the separate mutual-TLS node directory listener")
	managePackages := flag.Bool("manage-packages", false, "offer built-in packages for scoped administrator installation")
	externalPlugins := flag.String("external-plugins", "", "trusted external plugin pin file (JSON), disabled by default")
	sources := hostPackageSources(flag.CommandLine)
	flag.Parse()

	if *showVersion {
		fmt.Printf("nerv-web %s (%s, %s)\n", buildVersion, buildCommit, buildDate)
		return
	}

	resolvedStatic := strings.TrimSpace(*staticRoot)
	certPath := strings.TrimSpace(*tlsCert)
	if certPath == "" {
		certPath = strings.TrimSpace(os.Getenv("NERV_WEB_TLS_CERT"))
	}
	keyPath := strings.TrimSpace(*tlsKey)
	if keyPath == "" {
		keyPath = strings.TrimSpace(os.Getenv("NERV_WEB_TLS_KEY"))
	}
	if (certPath == "") != (keyPath == "") {
		fmt.Fprintln(os.Stderr, "nerv-web: -tls-cert and -tls-key must be provided together")
		os.Exit(1)
	}
	if *unixSock != "" && certPath != "" {
		fmt.Fprintln(os.Stderr, "nerv-web: cannot combine -unix with -tls-cert/-tls-key")
		os.Exit(1)
	}
	rawHosts := strings.TrimSpace(*allowHosts)
	if rawHosts == "" {
		rawHosts = strings.TrimSpace(os.Getenv("NERV_WEB_ALLOW_HOSTS"))
	}
	var extraAllowedHosts []string
	for _, item := range strings.Split(rawHosts, ",") {
		if h := strings.TrimSpace(item); h != "" {
			extraAllowedHosts = append(extraAllowedHosts, h)
		}
	}
	resolvedBasePath := strings.TrimSpace(*basePath)
	if resolvedBasePath == "" {
		resolvedBasePath = strings.TrimSpace(os.Getenv("NERV_WEB_BASE_PATH"))
	}
	normBasePath, bpErr := web.NormalizeBasePath(resolvedBasePath)
	if bpErr != nil {
		fmt.Fprintf(os.Stderr, "nerv-web: %v\n", bpErr)
		os.Exit(1)
	}
	proxyRoutes, rtErr := parseRouteEntries(routeFlags, os.Getenv("NERV_WEB_ROUTES"))
	if rtErr != nil {
		fmt.Fprintf(os.Stderr, "nerv-web: %v\n", rtErr)
		os.Exit(1)
	}
	vhostRoutes, vhErr := parseRouteEntries(vhostFlags, os.Getenv("NERV_WEB_VHOSTS"))
	if vhErr != nil {
		fmt.Fprintf(os.Stderr, "nerv-web: %v\n", vhErr)
		os.Exit(1)
	}

	if *unixSock == "" && !*allowNonLoopback && !web.IsLoopbackListenAddr(*addr) {
		fmt.Fprintf(os.Stderr, "nerv-web: refusing non-loopback bind address %q without -allow-non-loopback\n", *addr)
		os.Exit(1)
	}

	statePath := *dataDir
	if statePath == "" {
		statePath = os.Getenv("NERV_DATA_DIR")
	}
	if statePath == "" {
		statePath = filepath.Join(".nerv", "state")
	}

	schedCtx, stopSched := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSched()
	st, err := jsonl.New(statePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv-web: open state store: %v\n", err)
		os.Exit(1)
	}

	svc := app.NewService(st, declass.New()).WithWorkdirFS(workdir.Local{}).WithRepositoryPorts(gitrepo.Local()).WithSessionStores(sessionstore.Local())
	explicitCfg := strings.TrimSpace(*cfgFlag) != "" || strings.TrimSpace(os.Getenv("NERV_CONFIG")) != ""
	cfgPath := strings.TrimSpace(*cfgFlag)
	if cfgPath == "" {
		cfgPath = strings.TrimSpace(os.Getenv("NERV_CONFIG"))
	}
	if cfgPath == "" {
		cfgPath = "nerv.toml"
	}
	_, statErr := os.Stat(cfgPath)
	if statErr == nil || explicitCfg || !os.IsNotExist(statErr) {
		cfg, cErr := config.Load(cfgPath)
		if cErr != nil {
			fmt.Fprintf(os.Stderr, "nerv-web: load %s: %v\n", cfgPath, cErr)
			os.Exit(1)
		}
		if tErr := svc.EnforcePersistedDeploymentTier(cfg.DeploymentTier, true); tErr != nil {
			fmt.Fprintf(os.Stderr, "nerv-web: %v\n", tErr)
			os.Exit(1)
		}
		allowLoopback := os.Getenv("NERV_ALLOW_LOOPBACK_CONNECTOR") == "1"
		disableSandbox := os.Getenv("NERV_DISABLE_OS_SANDBOX") == "1"
		if rErr := engine.ValidateRuntimeOptions(engine.Options{
			DisableOSSandbox:     disableSandbox,
			AllowLoopbackTargets: allowLoopback,
		}, cfg); rErr != nil {
			fmt.Fprintf(os.Stderr, "nerv-web: %v\n", rErr)
			os.Exit(1)
		}
		svc.WithRepoModuleBoundaries(cfg.RepoModuleBoundaries).WithOrgOptimizationPolicy(app.OrgOptimizationPolicy{
			WindowDays:        cfg.OrgOptimization.WindowDays,
			MinSamples:        cfg.OrgOptimization.MinSamples,
			DeferCooldownDays: cfg.OrgOptimization.DeferCooldownDays,
			DeferCooldownSet:  cfg.OrgOptimization.DeferCooldownSet,
		})
		if *disableDelegates {
			if wErr := engine.WireConnectors(svc, cfg, allowLoopback); wErr != nil {
				fmt.Fprintf(os.Stderr, "nerv-web: wire connectors: %v\n", wErr)
				os.Exit(1)
			}
		} else if *enableExecution {
			if wErr := engine.WireExecution(svc, engine.Options{
				WorkerContext:        schedCtx,
				StateDir:             statePath,
				ConfigPath:           cfgPath,
				RepoRoot:             *repoRoot,
				DisableOSSandbox:     disableSandbox,
				AllowLoopbackTargets: allowLoopback,
			}, cfg); wErr != nil {
				fmt.Fprintf(os.Stderr, "nerv-web: wire execution engine: %v\n", wErr)
				os.Exit(1)
			}
		} else {
			if wErr := engine.WireWebConsult(svc, engine.Options{
				WorkerContext:        schedCtx,
				StateDir:             statePath,
				ConfigPath:           cfgPath,
				RepoRoot:             *repoRoot,
				ConsultOnly:          true,
				DisableOSSandbox:     disableSandbox,
				AllowLoopbackTargets: allowLoopback,
			}, cfg); wErr != nil {
				fmt.Fprintf(os.Stderr, "nerv-web: wire runtime: %v\n", wErr)
				os.Exit(1)
			}
		}
	} else {
		if tErr := svc.EnforcePersistedDeploymentTier("", false); tErr != nil {
			fmt.Fprintf(os.Stderr, "nerv-web: %v\n", tErr)
			os.Exit(1)
		}
		if *enableExecution && !*disableDelegates {
			if wErr := engine.WireExecution(svc, engine.Options{
				WorkerContext:        schedCtx,
				StateDir:             statePath,
				ConfigPath:           cfgPath,
				RepoRoot:             *repoRoot,
				DisableOSSandbox:     os.Getenv("NERV_DISABLE_OS_SANDBOX") == "1",
				AllowLoopbackTargets: os.Getenv("NERV_ALLOW_LOOPBACK_CONNECTOR") == "1",
			}, nil); wErr != nil {
				fmt.Fprintf(os.Stderr, "nerv-web: wire execution engine: %v\n", wErr)
				os.Exit(1)
			}
		}
	}

	allowLoopback := os.Getenv("NERV_ALLOW_LOOPBACK_CONNECTOR") == "1"
	var directory *nodecatalog.Catalog
	if *peerConfig != "" {
		directory, err = nodecatalog.Load(*peerConfig, func(ctx context.Context, p nodecatalog.Peer) ([]nodecatalog.Seat, error) {
			seats, e := svc.ListSeats(ctx, p.Zone)
			if e != nil {
				return nil, e
			}
			runtime := svc.SeatRuntimeStates(p.Zone, svc.ListActiveRuns(p.Zone))
			var public []nodecatalog.Seat
			for _, entry := range p.Publish {
				st, ok := seats[entry.Seat]
				if ok && svc.SeatMatchesRemoteScope(st, p.Zone, p.Project) {
					state := runtime[entry.Seat]
					public = append(public, nodecatalog.Seat{Handoff: entry.Handoff, ID: entry.Seat, Role: entry.Role, Environment: entry.Environment, Busy: state.ActiveRuns > 0 || state.State == "working"})
				}
			}
			return public, nil
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "node catalog:", err)
			os.Exit(1)
		}
		directory.SetLocalVersionInfo(localBuildVersionInfo())
		if err := directory.EnableHandoffs(filepath.Join(statePath, "remote-handoffs"), svc.ConsultPublishedSeat); err != nil {
			fmt.Fprintln(os.Stderr, "remote handoffs:", err)
			os.Exit(1)
		}
		directory.SetRemoteReplyHandler(func(ctx context.Context, reply port.RemoteReply) {
			_, _ = svc.HandleRemoteHandoffReply(ctx, reply)
		})
		directory.SetHandoffFinalized(func(ctx context.Context, h nodecatalog.Handoff, action string) {
			if (action == "release" || action == "reject") && strings.TrimSpace(h.CaseID) != "" {
				_, _ = svc.SetCaseArchived(ctx, h.CaseID, true)
			}
		})
		svc.ConfigureRemotePeers(directory)
		go func() {
			ticker := time.NewTicker(20 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-schedCtx.Done():
					return
				case <-ticker.C:
					_ = svc.PollPendingRemoteHandoffs(schedCtx)
				}
			}
		}()

	}
	var provider web.IdentityProvider
	realState, err := filepath.EvalSymlinks(statePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	realState, err = filepath.Abs(realState)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	oidcFile := filepath.Join(webcred.Directory(), fmt.Sprintf("%x.oidc.json", sha256.Sum256([]byte(realState))))
	envOIDC := os.Getenv("NERV_OIDC_ISSUER") != ""
	settings := web.OIDCSettings{}
	if envOIDC {
		settings = web.OIDCSettings{Issuer: os.Getenv("NERV_OIDC_ISSUER"), ClientID: os.Getenv("NERV_OIDC_CLIENT_ID"), Callback: os.Getenv("NERV_OIDC_CALLBACK"), Secret: os.Getenv("NERV_OIDC_CLIENT_SECRET")}
	} else {
		settings, err = web.ReadOIDCSettings(oidcFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, "cannot read saved OIDC settings:", err)
		}
	}
	os.Unsetenv("NERV_OIDC_CLIENT_SECRET")
	if settings.Issuer != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		provider, err = web.NewOIDC(ctx, settings.Issuer, settings.ClientID, settings.Secret, settings.Callback)
		cancel()
		if err != nil {
			fmt.Fprintln(os.Stderr, "OIDC initialization:", err)
			if envOIDC {
				os.Exit(1)
			}
		}
	}
	registry, err := hostCapabilities()
	if err != nil {
		log.Fatalf("invalid builtin feature catalog: %v", err)
	}
	featureNode := "local"
	if directory != nil && directory.LocalID() != "" {
		featureNode = directory.LocalID()
	}
	svc.WithNodeCapabilities(registry, featureNode)
	plan, err := composePackages(svc, *managePackages, sources)
	if err != nil {
		log.Fatal(err)
	}
	srv, err := web.NewServer(svc, st, web.Config{
		Capabilities:            registry,
		Packages:                plan.packages,
		IdentityProvider:        provider,
		OIDCFile:                oidcFile,
		EnvironmentOIDC:         envOIDC,
		UserFile:                filepath.Join(statePath, "web-users.json"),
		NodeCatalog:             directory,
		SessionToken:            os.Getenv("NERV_WEB_TOKEN"),
		OpenToken:               os.Getenv("NERV_WEB_OPEN_TOKEN"),
		AllowedHosts:            extraAllowedHosts,
		BasePath:                normBasePath,
		ProxyRoutes:             proxyRoutes,
		HostRoutes:              vhostRoutes,
		StaticRoot:              resolvedStatic,
		StaticFS:                embeddedConsoleFS(),
		ConfigPath:              cfgPath,
		StateDir:                statePath,
		EnableBootstrap:         true,
		AllowLoopbackConnectors: allowLoopback,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv-web: init server: %v\n", err)
		os.Exit(1)
	}
	if err := plan.approve(featureNode, srv.SetFeatureApproval); err != nil {
		srv.Close()
		log.Fatalf("package approval failed: %v", err)
	}
	if setupTok := srv.InitialSetupToken(); setupTok != "" {
		fmt.Fprintln(os.Stderr, "============================================================")
		fmt.Fprintln(os.Stderr, "NERV Initial Setup Required — open /setup in your browser")
		fmt.Fprintf(os.Stderr, "One-time unlock token: %s\n", setupTok)
		if tf := srv.SetupTokenFile(); tf != "" {
			fmt.Fprintf(os.Stderr, "Token file (0600):     %s\n", tf)
		}
		fmt.Fprintln(os.Stderr, "============================================================")
	}
	var restartRequested atomic.Bool
	defer func() {
		if !restartRequested.Load() {
			return
		}
		restartUpdatedBinary(startupExePath)
	}()
	srv.SetPeerUpgradeApplyOptions(nodecatalog.PeerApplyOptions{
		RestartFunc: func(ctx context.Context, man nodecatalog.UpgradeManifest) error {
			fmt.Fprintf(os.Stderr, "nerv-web: upgrade %s (%s) applied; scheduling graceful restart\n", man.UpgradeID, man.Version)
			restartRequested.Store(true)
			stopSched()
			return nil
		},
	})
	svc.Scheduler().Start(schedCtx, srv.NotifyZone)
	go srv.MonitorReleaseRollouts(schedCtx)
	go svc.MonitorPeerArchives(schedCtx)
	srv.ResumeShutdownPausedCases(schedCtx)
	go svc.MonitorMergedCheckpoints(schedCtx)
	go srv.StartOrgProvisionRecoveryLoop(schedCtx, 30*time.Second)
	go srv.StartPeerUpgradePoller(schedCtx, 60*time.Second)
	defer svc.CloseWorkers()
	defer svc.Scheduler().Stop()
	defer srv.Close()
	if *externalPlugins != "" {
		ctx, stop := context.WithCancel(schedCtx)
		done := make(chan struct{})
		go func() { defer close(done); watchPlugins(ctx, srv, *externalPlugins) }()
		defer func() { stop(); <-done }()
	}
	if directory != nil {
		directory.SetHandoffNotify(srv.NotifyNodeCatalog)
		directory.SetUpgradeSyncTrigger(func(ctx context.Context) []nodecatalog.PeerApplyResult {
			return srv.SyncPeerUpgradesNow(ctx)
		})
		stop, err := directory.Start(schedCtx, srv.NotifyNodeCatalog)
		if err != nil {
			fmt.Fprintln(os.Stderr, "node catalog:", err)
			os.Exit(1)
		}
		directory.SetLocalVersionInfo(localBuildVersionInfo())
		defer stop()
	}

	tokFile := filepath.Join(statePath, "web-session.token")
	openTokFile := filepath.Join(statePath, "web-open.token")
	httpSrv := &http.Server{
		ErrorLog:          log.New(soak.TLSLog{Monitor: &soak.Process, Output: os.Stderr}, "", log.LstdFlags),
		Addr:              *addr,
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
	}
	if certPath != "" {
		certLoader, tlErr := newReloadingCertLoader(certPath, keyPath)
		if tlErr != nil {
			fmt.Fprintf(os.Stderr, "nerv-web: load TLS keypair: %v\n", tlErr)
			os.Exit(1)
		}
		httpSrv.TLSConfig = &tls.Config{
			MinVersion:     tls.VersionTLS12,
			GetCertificate: certLoader.GetCertificate,
		}
	}
	go func() {
		if err := srv.RecoverReleaseTests(schedCtx); err != nil && schedCtx.Err() == nil {
			fmt.Fprintln(os.Stderr, "release test recovery:", err)
		}
		go svc.MonitorReleasePromotions(schedCtx)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-schedCtx.Done():
				return
			case <-ticker.C:
				if err := svc.RecoverAgentVerifications(schedCtx); err != nil && schedCtx.Err() == nil {
					fmt.Fprintln(os.Stderr, "verification recovery:", err)
				}
			}
		}
	}()
	go func() {
		<-schedCtx.Done()
		stopSched()
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
		_ = httpSrv.Close()
	}()
	if *unixSock != "" {
		ln, lErr := listenUnixSocketSafely(*unixSock)
		if lErr != nil {
			fmt.Fprintf(os.Stderr, "nerv-web: listen unix %s: %v\n", *unixSock, lErr)
			os.Exit(1)
		}
		defer ln.Close()
		soak.Process.Start(schedCtx, localBuildVersionInfo().CommitSHA, statePath, soak.RSS, false)
		if cErr := webcred.Publish(statePath, srv.Token(), srv.OpenToken()); cErr != nil {
			fmt.Fprintln(os.Stderr, "nerv-web:", cErr)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stdout, "nerv-web listening on unix:%s [0600] (credentials: %s, open: %s [0600])\n", *unixSock, tokFile, openTokFile)
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "nerv-web: %v\n", err)
			os.Exit(1)
		}
		return
	}

	listener, err := listenWithCredentials(*addr, statePath, srv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "nerv-web:", err)
		os.Exit(1)
	}
	defer listener.Close()
	soak.Process.Start(schedCtx, localBuildVersionInfo().CommitSHA, statePath, soak.RSS, certPath != "")
	mountSuffix := ""
	if normBasePath != "" {
		mountSuffix = normBasePath + "/"
	}
	if certPath != "" {
		fmt.Fprintf(os.Stdout, "nerv-web listening on https://%s%s [TLS 1.2+ auto-reload] (credentials: %s, open: %s [0600])\n", *addr, mountSuffix, tokFile, openTokFile)
		if err := httpSrv.ServeTLS(listener, "", ""); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "nerv-web: %v\n", err)
			os.Exit(1)
		}
		return
	}
	fmt.Fprintf(os.Stdout, "nerv-web listening on http://%s%s (credentials: %s, open: %s [0600])\n", *addr, mountSuffix, tokFile, openTokFile)
	if err := httpSrv.Serve(listener); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "nerv-web: %v\n", err)
		os.Exit(1)
	}
}

type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

func parseRouteEntries(flagVals []string, envVal string) (map[string]string, error) {
	var raw []string
	raw = append(raw, flagVals...)
	for _, part := range strings.Split(strings.TrimSpace(envVal), ",") {
		if strings.TrimSpace(part) != "" {
			raw = append(raw, strings.TrimSpace(part))
		}
	}
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(raw))
	for _, entry := range raw {
		pfx, target, ok := strings.Cut(entry, "=")
		if !ok || strings.TrimSpace(pfx) == "" || strings.TrimSpace(target) == "" {
			return nil, fmt.Errorf("invalid -route %q (want /subpath=http://127.0.0.1:PORT)", entry)
		}
		out[strings.TrimSpace(pfx)] = strings.TrimSpace(target)
	}
	return out, nil
}

type cachedKeyPair struct {
	cert    *tls.Certificate
	certMod time.Time
	keyMod  time.Time
}

type reloadingCertLoader struct {
	defaultCertPath string
	defaultKeyPath  string
	tlsRoot         string
	mu              sync.Mutex
	byKey           map[string]cachedKeyPair
}

func newReloadingCertLoader(certPath, keyPath string) (*reloadingCertLoader, error) {
	var tlsRoot string
	if filepath.Base(certPath) == "fullchain.pem" && filepath.Base(keyPath) == "privkey.pem" {
		parent := filepath.Dir(certPath)
		if parent == filepath.Dir(keyPath) {
			tlsRoot = filepath.Dir(parent)
		}
	}
	l := &reloadingCertLoader{
		defaultCertPath: certPath,
		defaultKeyPath:  keyPath,
		tlsRoot:         tlsRoot,
		byKey:           make(map[string]cachedKeyPair),
	}
	if _, err := l.loadPair(certPath, keyPath); err != nil {
		return nil, err
	}
	return l, nil
}

func isSafeSNIHostname(host string) bool {
	if host == "" || len(host) > 253 || strings.Contains(host, "..") || strings.ContainsAny(host, `/\`) {
		return false
	}
	for _, r := range host {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-') {
			return false
		}
	}
	return true
}

func (l *reloadingCertLoader) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if hello != nil && l.tlsRoot != "" {
		sni := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(hello.ServerName), "."))
		if isSafeSNIHostname(sni) {
			candCert := filepath.Join(l.tlsRoot, sni, "fullchain.pem")
			candKey := filepath.Join(l.tlsRoot, sni, "privkey.pem")
			if _, stErr := os.Stat(candCert); stErr == nil {
				if pair, err := l.loadPair(candCert, candKey); err == nil {
					return pair, nil
				}
			}
		}
	}
	return l.loadPair(l.defaultCertPath, l.defaultKeyPath)
}

func (l *reloadingCertLoader) loadPair(certPath, keyPath string) (*tls.Certificate, error) {
	cacheKey := certPath + "|" + keyPath
	cInfo, cErr := os.Stat(certPath)
	kInfo, kErr := os.Stat(keyPath)
	l.mu.Lock()
	defer l.mu.Unlock()
	if cur, ok := l.byKey[cacheKey]; ok && cErr == nil && kErr == nil && cur.cert != nil &&
		cInfo.ModTime().Equal(cur.certMod) && kInfo.ModTime().Equal(cur.keyMod) {
		return cur.cert, nil
	}
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		if cur, ok := l.byKey[cacheKey]; ok && cur.cert != nil {
			return cur.cert, nil
		}
		return nil, err
	}
	entry := cachedKeyPair{cert: &pair}
	if cErr == nil {
		entry.certMod = cInfo.ModTime()
	}
	if kErr == nil {
		entry.keyMod = kInfo.ModTime()
	}
	l.byKey[cacheKey] = entry
	return entry.cert, nil
}

func listenWithCredentials(addr, statePath string, srv *web.Server) (net.Listener, error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	if err = webcred.Publish(statePath, srv.Token(), srv.OpenToken()); err != nil {
		listener.Close()
		return nil, err
	}
	return listener, nil
}

// listenUnixSocketSafely binds a 0600 Unix domain socket WITHOUT clobbering regular files/symlinks/dirs
// or hijacking an active listener; only dead stale sockets owned by the current UID are cleaned up.
func listenUnixSocketSafely(sockPath string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(sockPath); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("refusing to overwrite non-socket path %s (mode %s)", sockPath, info.Mode())
		}
		if c, dErr := net.DialTimeout("unix", sockPath, 300*time.Millisecond); dErr == nil {
			_ = c.Close()
			return nil, fmt.Errorf("unix socket %s is already in use by an active server", sockPath)
		}
		if err := os.Remove(sockPath); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(sockPath, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}
