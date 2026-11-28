package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/engine"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/adapter/webcred"
	"github.com/sayaya1090/nerv/internal/app"
)

var (
	buildVersion = "dev"
	buildCommit  = "none"
	buildDate    = "unknown"
)

func main() {
	showVersion := flag.Bool("version", false, "print nerv-web build version and exit")
	addr := flag.String("addr", "127.0.0.1:18180", "loopback listen address (127.0.0.1:<port> or [::1]:<port>)")
	unixSock := flag.String("unix", "", "optional 0600 Unix domain socket path (replaces TCP listener when set)")
	allowNonLoopback := flag.Bool("allow-non-loopback", false, "explicit opt-in to bind non-loopback interfaces")
	staticRoot := flag.String("static", "", "compiled GWT console static directory (auto-detects clients/web/ui/build/console or embedded console when omitted)")
	dataDir := flag.String("state", "", "state directory (default $NERV_DATA_DIR or .nerv/state)")
	cfgFlag := flag.String("config", "", "path to nerv.toml (default $NERV_CONFIG or ./nerv.toml)")
	repoRoot := flag.String("repo", "", "optional repository root for isolated execution cells (when -enable-execution is set)")
	enableExecution := flag.Bool("enable-execution", false, "opt-in to wire isolated Work/Verify/Integration Cell execution on nerv-web")
	disableDelegates := flag.Bool("disable-delegates", false, "disable live read-only Consult delegates for /api/decisions/ask")
	flag.Parse()

	if *showVersion {
		fmt.Printf("nerv-web %s (%s, %s)\n", buildVersion, buildCommit, buildDate)
		return
	}

	resolvedStatic := strings.TrimSpace(*staticRoot)
	if resolvedStatic == "" {
		cand := filepath.Join("clients", "web", "ui", "build", "console")
		if info, stErr := os.Stat(filepath.Join(cand, "index.html")); stErr == nil && !info.IsDir() {
			resolvedStatic = cand
		}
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

	st, err := jsonl.New(statePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv-web: open state store: %v\n", err)
		os.Exit(1)
	}
	svc := app.NewService(st, declass.New())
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
		if *disableDelegates {
			if wErr := engine.WireConnectors(svc, cfg, allowLoopback); wErr != nil {
				fmt.Fprintf(os.Stderr, "nerv-web: wire connectors: %v\n", wErr)
				os.Exit(1)
			}
		} else if *enableExecution {
			if wErr := engine.WireExecution(svc, engine.Options{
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
	srv, err := web.NewServer(svc, st, web.Config{
		SessionToken:            os.Getenv("NERV_WEB_TOKEN"),
		OpenToken:               os.Getenv("NERV_WEB_OPEN_TOKEN"),
		StaticRoot:              resolvedStatic,
		StaticFS:                embeddedConsoleFS(),
		ConfigPath:              cfgPath,
		AllowLoopbackConnectors: allowLoopback,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv-web: init server: %v\n", err)
		os.Exit(1)
	}
	schedCtx, stopSched := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSched()
	svc.Scheduler().Start(schedCtx, srv.NotifyZone)
	defer svc.Scheduler().Stop()

	tokFile := filepath.Join(statePath, "web-session.token")
	openTokFile := filepath.Join(statePath, "web-open.token")
	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
	}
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
	fmt.Fprintf(os.Stdout, "nerv-web listening on http://%s (credentials: %s, open: %s [0600])\n", *addr, tokFile, openTokFile)
	if err := httpSrv.Serve(listener); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "nerv-web: %v\n", err)
		os.Exit(1)
	}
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
