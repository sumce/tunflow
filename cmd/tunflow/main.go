// Command tunflow is the TunFlow controller.
//
// It is a single Go binary that opens the embedded SQLite database, serves the
// versioned management API and optionally serves the WebUI from a directory on
// disk or from assets embedded at build time (`-tags embedweb`). The default
// listen address is loopback so the API is not exposed to the LAN or WAN.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/sumce/tunflow/internal/api"
	"github.com/sumce/tunflow/internal/core"
	iface "github.com/sumce/tunflow/internal/interface"
	"github.com/sumce/tunflow/internal/monitor"
	"github.com/sumce/tunflow/internal/operations"
	"github.com/sumce/tunflow/internal/quality"
	"github.com/sumce/tunflow/internal/server"
	"github.com/sumce/tunflow/internal/storage"
	"github.com/sumce/tunflow/internal/subscription"
	"github.com/sumce/tunflow/web"
)

const (
	defaultListen   = "127.0.0.1:8080"
	defaultDataDir  = "./data"
	shutdownTimeout = 10 * time.Second
)

// Build metadata is injected by the release and OpenWrt build jobs. Keeping the
// controller, embedded WebUI and package revision on the same version string
// lets the UI answer whether an upgrade actually took effect.
var (
	version         = api.DefaultVersion
	webuiVersion    = ""
	packageRevision = ""
	commit          = ""
	buildTime       = ""
)

// listenFunc is replaced by tests to bind an ephemeral port while still
// observing the address the controller was asked to listen on.
var listenFunc = net.Listen

// newReleaseResolver and newCoreDownloader are replaced by tests that need a
// deterministic offline resolver/downloader. Production always uses the real
// official GitHub metadata resolver and the HTTPS downloader.
var (
	newReleaseResolver = func() (core.ReleaseResolver, error) {
		return core.NewResolver(core.ResolverOptions{})
	}
	newCoreDownloader = func() core.Downloader {
		return core.NewHTTPDownloader(core.DownloaderOptions{})
	}
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "tunflow: %v\n", err)
		os.Exit(1)
	}
}

// run parses flags, opens the database, starts the HTTP server and blocks
// until ctx is cancelled or the server fails. Cancelling ctx triggers a
// graceful shutdown that drains in-flight requests before the database closes.
func run(ctx context.Context, args []string, stderr io.Writer) error {
	startedAt := time.Now().UTC()
	flags := flag.NewFlagSet("tunflow", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), "TunFlow controller %s\n\nUsage:\n  tunflow [flags]\n\nFlags:\n", version)
		flags.PrintDefaults()
	}
	auth := flags.Bool("auth", false, "require local admin or viewer credentials from data-dir/access.json")
	listen := flags.String("listen", envOrDefault("TUNFLOW_LISTEN", defaultListen), "HTTP listen address (env TUNFLOW_LISTEN)")
	webDir := flags.String("web-dir", envOrDefault("TUNFLOW_WEB_DIR", ""), "directory containing a built WebUI; overrides embedded assets (env TUNFLOW_WEB_DIR)")
	dataDir := flags.String("data-dir", envOrDefault("TUNFLOW_DATA_DIR", defaultDataDir), "directory for the SQLite database and verified core archives (env TUNFLOW_DATA_DIR)")
	runtimeDir := flags.String("runtime-dir", envOrDefault("TUNFLOW_RUNTIME_DIR", ""), "private directory for extracted Mihomo binaries and runtime config; defaults to <data-dir>/runtime (env TUNFLOW_RUNTIME_DIR)")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil // Usage was printed to stderr; -h is not a failure.
		}
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(flags.Args(), " "))
	}
	if strings.TrimSpace(*listen) == "" {
		return errors.New("-listen must not be empty")
	}
	if strings.TrimSpace(*dataDir) == "" {
		return errors.New("-data-dir must not be empty")
	}

	host, _, splitErr := net.SplitHostPort(*listen)
	if splitErr != nil || (!net.ParseIP(host).IsLoopback() && host != "localhost") {
		return errors.New("management listener requires a loopback IP")
	}
	logger := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	// Take the data directory lock before touching SQLite or any file below the
	// data directory. Migrations, staging recovery and interrupted-task
	// marking all run during startup and must never race another instance that
	// is already using the same directory. The lock is released last: defers
	// below are registered after this one, so downloads stop, then the database
	// closes, and only then is the directory unlocked.
	dataDirLock, err := storage.AcquireDataDirLock(*dataDir)
	if err != nil {
		if errors.Is(err, storage.ErrDataDirLocked) {
			return fmt.Errorf("another TunFlow instance is already using data directory %q: %w", *dataDir, err)
		}
		return err
	}
	defer func() {
		if err := dataDirLock.Release(); err != nil {
			logger.Error("failed to release data directory lock", "data_dir", *dataDir, "error", err)
		}
	}()

	dbPath := filepath.Join(*dataDir, storage.FileName)
	store, err := storage.Open(ctx, dbPath)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := store.Close(); cerr != nil {
			logger.Error("failed to close database", "error", cerr)
		}
	}()

	resolver, err := newReleaseResolver()
	if err != nil {
		return err
	}
	coreStore, err := storage.NewCoreStore(store, *dataDir)
	if err != nil {
		return err
	}
	downloads, err := core.NewDownloadManager(ctx, core.DownloadManagerOptions{
		Resolver:   resolver,
		Downloader: newCoreDownloader(),
		Store:      coreStore,
	})
	if err != nil {
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := downloads.Shutdown(shutdownCtx); err != nil {
			logger.Error("failed to stop core downloads", "error", err)
		}
	}()

	subscriptionManager, err := subscription.NewManager(subscription.Options{DB: store.DB()})
	if err != nil {
		return err
	}
	interfaceManager, err := iface.NewManager(iface.Options{
		DB:         store.DB(),
		DataDir:    *dataDir,
		RuntimeDir: strings.TrimSpace(*runtimeDir),
		Artifacts:  coreStore,
		Nodes:      subscriptionManager,
	})
	if err != nil {
		return err
	}
	if err := interfaceManager.Restore(ctx); err != nil {
		return fmt.Errorf("restore interfaces: %w", err)
	}
	subscriptionManager.SetDelayTester(interfaceManager)
	dashboardMonitor, err := monitor.New(ctx, monitor.Options{
		Traffic:   interfaceManager,
		Store:     store,
		StartedAt: startedAt,
		Logger:    logger,
	})
	if err != nil {
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := interfaceManager.Shutdown(shutdownCtx); err != nil {
			logger.Error("failed to stop interfaces", "error", err)
		}
	}()
	qualityService, err := quality.New(ctx, quality.Options{
		Catalog:  subscriptionManager,
		Speed:    interfaceManager,
		Settings: store,
	})
	if err != nil {
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := qualityService.Shutdown(shutdownCtx); err != nil {
			logger.Error("failed to stop node quality tasks", "error", err)
		}
	}()

	ops, err := operations.New(ctx, store, subscriptionManager, interfaceManager, resolver, downloads)
	if err != nil {
		return err
	}
	app, err := server.New(server.Options{
		Operations:    ops,
		Version:       version,
		WebUIVersion:  webuiVersion,
		Revision:      packageRevision,
		Commit:        commit,
		BuildTime:     buildTime,
		StartedAt:     startedAt,
		Logger:        logger,
		WebDir:        *webDir,
		WebFS:         web.Assets(),
		WebUIEmbedded: web.Embedded(),
		Releases:      resolver,
		Downloads:     downloads,
		Interfaces:    interfaceManager,
		Subscriptions: subscriptionManager,
		Nodes:         subscriptionManager,
		Monitor:       dashboardMonitor,
		Quality:       qualityService,
	})
	if err != nil {
		return err
	}

	handler := app.Handler()
	if *auth {
		protect, err := server.InitAccess(*dataDir)
		if err != nil {
			return err
		}
		handler = protect(handler)
	}
	ln, err := listenFunc("tcp", *listen)
	if err != nil {
		return fmt.Errorf("listen on %q: %w", *listen, err)
	}

	stopMonitor := dashboardMonitor.Start(ctx)
	defer stopMonitor()
	stopOps := ops.Start(ctx)
	defer stopOps()
	httpServer := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		// ReadTimeout and WriteTimeout stay unset so long-lived streams
		// (SSE/WebSocket) can be added later without being cut off. IdleTimeout
		// still reaps unused keep-alive connections, and ReadHeaderTimeout
		// bounds slow-header clients.
		IdleTimeout: 120 * time.Second,
		ErrorLog:    slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}

	logger.Info("starting tunflow controller",
		"version", version,
		"listen", ln.Addr().String(),
		"data_dir", *dataDir,
		"database", dbPath,
		"webui_source", string(app.WebUISource()),
		"webui_embedded", web.Embedded(),
	)

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- httpServer.Serve(ln)
	}()

	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("http server: %w", err)

	case <-ctx.Done():
		logger.Info("shutdown requested; draining HTTP connections", "timeout", shutdownTimeout.String())
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			// Force close connections that did not drain in time.
			_ = httpServer.Close()
			return fmt.Errorf("graceful shutdown: %w", err)
		}
		if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
		logger.Info("tunflow controller stopped")
		return nil
	}
}

// envOrDefault returns the value of key when it is set and non-empty, or
// fallback otherwise. An empty environment variable is treated as unset so
// that `TUNFLOW_WEB_DIR=` does not produce a bogus empty directory override.
func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
