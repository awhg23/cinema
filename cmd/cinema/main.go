// Command cinema serves the two-person movie diary as a single static binary.
//
// It runs in three modes:
//   - Windows service (started by the Service Control Manager via sc.exe)
//   - console process (Linux systemd/shell, or Windows for debugging)
//   - one-shot database backup (`cinema -backup-dest <path>`)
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
	"strings"
	"syscall"
	"time"

	"cinema/internal/config"
	"cinema/internal/logging"
	"cinema/internal/store"
	"cinema/internal/web"
)

// version is injected at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("cinema", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	showVersion := fs.Bool("version", false, "print version and exit")
	backupDest := fs.String("backup-dest", "", "write a consistent SQLite snapshot to this path and exit")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Println(version)
		return 0
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cinema: %v\n", err)
		return 2
	}

	logger, closeLog, err := newLogger(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cinema: %v\n", err)
		return 2
	}
	defer closeLog()
	slog.SetDefault(logger)

	if strings.TrimSpace(*backupDest) != "" {
		if err := backupDatabase(cfg, *backupDest); err != nil {
			logger.Error("backup failed", "dest", *backupDest, "err", err)
			return 1
		}
		logger.Info("backup written", "dest", *backupDest, "version", version)
		return 0
	}

	if err := runService(cfg, logger); err != nil {
		logger.Error("service stopped with error", "err", err)
		return 1
	}
	return 0
}

// newLogger sends logs to stdout or, when CINEMA_LOG_FILE is set, to a
// size-rotated file (required for Windows services, which have no console).
func newLogger(cfg config.Config) (*slog.Logger, func(), error) {
	var w io.Writer = os.Stdout
	closeFn := func() {}

	if cfg.LogFile != "" {
		rw, err := logging.NewRotatingWriter(cfg.LogFile, cfg.LogMaxBytes, cfg.LogBackups)
		if err != nil {
			return nil, nil, err
		}
		w = rw
		closeFn = func() { _ = rw.Close() }
	}
	logger := slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo}))
	return logger, closeFn, nil
}

func backupDatabase(cfg config.Config, dest string) error {
	if _, err := os.Stat(cfg.DBPath); err != nil {
		return fmt.Errorf("database not found at %s: %w", cfg.DBPath, err)
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return st.BackupTo(ctx, dest)
}

// runConsole blocks until SIGINT/SIGTERM.
func runConsole(cfg config.Config, logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runApp(cfg, logger, nil, ctx.Done())
}

// runApp starts the HTTP server and returns after a clean shutdown. ready is
// called once the listener is bound (used to report SERVICE_RUNNING).
func runApp(cfg config.Config, logger *slog.Logger, ready func(), stop <-chan struct{}) error {
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer st.Close()

	srv, err := web.New(cfg, st, logger)
	if err != nil {
		return fmt.Errorf("init server: %w", err)
	}

	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Addr, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.RunMaintenance(ctx)

	serveErr := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	logger.Info("listening",
		"addr", cfg.Addr,
		"base_url", cfg.BaseURL,
		"data_dir", cfg.DataDir,
		"log_file", cfg.LogFile,
		"poster_format", cfg.PosterFormat,
		"mock_search", cfg.MockSearch(),
		"version", version,
	)
	if ready != nil {
		ready()
	}

	select {
	case err := <-serveErr:
		logger.Error("http server failed", "err", err)
		cancel()
		_ = httpSrv.Close()
		return err
	case <-stop:
	}

	logger.Info("shutting down")
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelShutdown()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("graceful shutdown incomplete", "err", err)
	}
	if err := st.Checkpoint(shutdownCtx); err != nil {
		logger.Warn("wal checkpoint failed", "err", err)
	}
	return nil
}
