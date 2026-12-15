//go:build windows

package main

import (
	"log/slog"
	"time"

	"golang.org/x/sys/windows/svc"

	"cinema/internal/config"
)

// serviceName must match the name used by sc.exe in deploy/windows scripts.
const serviceName = "Cinema"

// runService registers with the Service Control Manager when the process was
// started by SCM, and otherwise falls back to console mode. This is what makes
// sc.exe native hosting possible without NSSM or any wrapper.
func runService(cfg config.Config, logger *slog.Logger) error {
	isService, err := svc.IsWindowsService()
	if err != nil {
		return err
	}
	if !isService {
		return runConsole(cfg, logger)
	}
	return svc.Run(serviceName, &cinemaService{cfg: cfg, logger: logger})
}

type cinemaService struct {
	cfg    config.Config
	logger *slog.Logger
}

func (s *cinemaService) Execute(args []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}

	stop := make(chan struct{})
	ready := make(chan struct{})
	errCh := make(chan error, 1)

	go func() {
		errCh <- runApp(s.cfg, s.logger, func() { close(ready) }, stop)
	}()

	// Wait for the listener (or an early failure) before reporting RUNNING so
	// SCM/sc.exe start reports the real outcome.
	select {
	case <-ready:
	case err := <-errCh:
		s.logger.Error("startup failed", "err", err)
		status <- svc.Status{State: svc.Stopped}
		return false, 1
	case <-time.After(30 * time.Second):
		s.logger.Error("startup timed out waiting for the listener")
		close(stop)
		<-errCh
		status <- svc.Status{State: svc.Stopped}
		return false, 1
	}

	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	s.logger.Info("windows service running", "name", serviceName)

	for {
		select {
		case err := <-errCh:
			if err != nil {
				s.logger.Error("server exited", "err", err)
				status <- svc.Status{State: svc.Stopped}
				return false, 1
			}
			status <- svc.Status{State: svc.Stopped}
			return false, 0
		case req := <-requests:
			switch req.Cmd {
			case svc.Interrogate:
				status <- req.CurrentStatus
			case svc.Stop, svc.Shutdown:
				s.logger.Info("stop requested", "cmd", req.Cmd)
				status <- svc.Status{State: svc.StopPending}
				close(stop)
				select {
				case err := <-errCh:
					if err != nil {
						s.logger.Error("shutdown error", "err", err)
						status <- svc.Status{State: svc.Stopped}
						return false, 1
					}
					status <- svc.Status{State: svc.Stopped}
					return false, 0
				case <-time.After(30 * time.Second):
					s.logger.Error("shutdown timed out")
					status <- svc.Status{State: svc.Stopped}
					return false, 1
				}
			}
		}
	}
}
