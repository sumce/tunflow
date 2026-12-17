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

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/server"
	"github.com/sumce/tunflow/internal/storage"
	"github.com/sumce/tunflow/web"
)

const (
	defaultListen   = "127.0.0.1:8080"
	defaultDataDir  = "./data"
	shutdownTimeout = 10 * time.Second
)

// version is the TunFlow controller version reported by the API. Override it at
// build time with:
//
//	go build -ldflags "-X main.version=x.y.z" ./cmd/tunflow
var version = "0.1.0-dev"

// listenFunc is replaced by tests to bind an ephemeral port while still
// observing the address the controller was asked to listen on.
var listenFunc = net.Listen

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
	flags := flag.NewFlagSet("tunflow", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), "TunFlow controller %s\n\nUsage:\n  tunflow [flags]\n\nFlags:\n", version)
		flags.PrintDefaults()
	}
	listen := flags.String("listen", envOrDefault("TUNFLOW_LISTEN", defaultListen), "HTTP listen address (env TUNFLOW_LISTEN)")
	webDir := flags.String("web-dir", envOrDefault("TUNFLOW_WEB_DIR", ""), "directory containing a built WebUI; overrides embedded assets (env TUNFLOW_WEB_DIR)")
	dataDir := flags.String("data-dir", envOrDefault("TUNFLOW_DATA_DIR", defaultDataDir), "directory for the SQLite database (env TUNFLOW_DATA_DIR)")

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

	logger := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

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

	resolver, err := core.NewResolver(core.ResolverOptions{})
	if err != nil {
		return err
	}
	coreStore, err := storage.NewCoreStore(store, *dataDir)
	if err != nil {
		return err
	}
	downloads, err := core.NewDownloadManager(ctx, core.DownloadManagerOptions{
		Resolver:   resolver,
		Downloader: core.NewHTTPDownloader(core.DownloaderOptions{}),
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

	app, err := server.New(server.Options{
		Version:       version,
		Logger:        logger,
		WebDir:        *webDir,
		WebFS:         web.Assets(),
		WebUIEmbedded: web.Embedded(),
		Releases:      resolver,
		Downloads:     downloads,
	})
	if err != nil {
		return err
	}

	ln, err := listenFunc("tcp", *listen)
	if err != nil {
		return fmt.Errorf("listen on %q: %w", *listen, err)
	}

	httpServer := &http.Server{
		Handler:           app.Handler(),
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
