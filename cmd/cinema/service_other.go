//go:build !windows

package main

import (
	"log/slog"

	"cinema/internal/config"
)

// runService has no SCM to talk to on Unix; the service manager (systemd)
// starts the process and signals it directly.
func runService(cfg config.Config, logger *slog.Logger) error {
	return runConsole(cfg, logger)
}
