// Command remote-dev is the browser-facing remote development shell for the
// agent-dev-env toolkit. Subcommands: serve, seed, healthcheck.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/config"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/identity"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/terminal"
	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/web"
)

const (
	seedTimeout        = 90 * time.Second
	healthcheckTimeout = 5 * time.Second
)

func logLevel(name string) slog.Level {
	switch strings.ToLower(name) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func newLogger(level string) *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel(level)}))
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: remote-dev {serve|seed|healthcheck}")
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		runServe()
	case "seed":
		runSeed()
	case "healthcheck":
		runHealthcheck()
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "remote-dev: unknown command %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func runServe() {
	cfg, err := config.LoadServe(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "remote-dev serve:", err)
		os.Exit(1)
	}
	logger := newLogger(cfg.LogLevel)

	backend := terminal.NewBackend(cfg.Workdir, cfg.TmuxSession)
	if err := backend.Check(); err != nil {
		logger.Error("terminal prerequisites are missing", "err", err)
		os.Exit(1)
	}

	server, err := web.New(cfg, logger)
	if err != nil {
		logger.Error("failed to construct server", "err", err)
		os.Exit(1)
	}

	httpServer := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("listening",
			"addr", httpServer.Addr,
			"domain", cfg.Domain,
			"username", cfg.Username,
			"workdir", cfg.Workdir,
			"session", cfg.TmuxSession,
		)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")
	// Long-lived SSE streams do not observe Shutdown's request-context cancel
	// promptly; cancel them explicitly before the drain window starts.
	server.CloseVoiceStreams()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Warn("shutdown did not complete cleanly", "err", err)
	}
}

func runSeed() {
	cfg, err := config.LoadSeed(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "remote-dev seed:", err)
		os.Exit(1)
	}
	logger := newLogger(cfg.LogLevel)
	client := identity.NewClient(cfg.AuthURL)
	client.APIToken = cfg.AuthAPIToken

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	seedCtx, cancel := context.WithTimeout(ctx, seedTimeout)
	defer cancel()

	if err := identity.WaitForAuth(seedCtx, client, 60*time.Second, logger); err != nil {
		logger.Error("auth is not reachable", "err", err)
		os.Exit(1)
	}
	if err := identity.SeedReconcile(seedCtx, client, identity.SeedConfig{
		Username:               cfg.Username,
		Password:               cfg.Password,
		Name:                   cfg.Username,
		ClientID:               cfg.ClientID,
		SpeechURL:              cfg.SpeechURL,
		SpeechAPIToken:         cfg.SpeechAPIToken,
		SpeechInterruptProfile: cfg.SpeechInterruptProfile,
	}, logger); err != nil {
		logger.Error("seed failed", "err", err)
		os.Exit(1)
	}
	logger.Info("seed complete", "username", cfg.Username)
}

func runHealthcheck() {
	cfg, err := config.LoadHealthcheck(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "remote-dev healthcheck:", err)
		os.Exit(1)
	}
	backend := terminal.NewBackend(cfg.Workdir, cfg.TmuxSession)
	if err := backend.Check(); err != nil {
		fmt.Fprintln(os.Stderr, "remote-dev healthcheck:", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), healthcheckTimeout)
	defer cancel()
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/healthz", cfg.Port)
	if err := probeHTTP(ctx, endpoint); err != nil {
		fmt.Fprintln(os.Stderr, "remote-dev healthcheck: HTTP probe failed:", err)
		os.Exit(1)
	}
}

// probeHTTP proves the browser-facing listener is accepting requests, not just
// that tmux and the workspace exist. /healthz re-runs the backend check.
func probeHTTP(ctx context.Context, endpoint string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("health endpoint returned status %d", response.StatusCode)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1024))
	return nil
}
