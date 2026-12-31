package setup

import (
	"context"
	"fmt"
	"sync"
)

// The setup engine intentionally does not import internal/daemon: the daemon
// imports internal/services, and internal/services will import internal/setup
// (setup API leaf), so a direct dependency would cycle. The CLI and daemon
// wire the real service manager (daemon.NewServiceManager) through these
// package-level hooks instead.

var (
	serviceHookMu         sync.RWMutex
	serviceInstaller      func(ctx context.Context, scope string) error
	serviceStatusProvider func() ServiceStatus
)

// SetServiceInstaller wires the service install hook used by RealEnv and the
// setup engine's service step. The function receives the normalized scope
// ("user" or "system"). Passing nil clears the hook and restores the default,
// which returns an actionable error naming the hook and the manual command.
func SetServiceInstaller(fn func(ctx context.Context, scope string) error) {
	serviceHookMu.Lock()
	serviceInstaller = fn
	serviceHookMu.Unlock()
}

// SetServiceStatusProvider wires the service status hook used by
// RealEnv.ServiceStatus. Passing nil clears the hook and restores the default
// "status unavailable" result.
func SetServiceStatusProvider(fn func() ServiceStatus) {
	serviceHookMu.Lock()
	serviceStatusProvider = fn
	serviceHookMu.Unlock()
}

// InstallService installs the daemon service through the wired installer hook.
// With no hook wired it returns an actionable error naming the hook and the
// manual install command.
func (e *RealEnv) InstallService(ctx context.Context, scope string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("setup: service install (%s scope): %w", scope, err)
	}
	serviceHookMu.RLock()
	installer := serviceInstaller
	serviceHookMu.RUnlock()
	if installer == nil {
		return fmt.Errorf("setup: service install (%s scope) is not available in-process: no service installer is wired; call setup.SetServiceInstaller from the CLI or daemon, or install the service manually with `meept-daemon service install`", scope)
	}
	if err := installer(ctx, scope); err != nil {
		return fmt.Errorf("setup: service install (%s scope): %w", scope, err)
	}
	return nil
}

// ServiceStatus reports the daemon service state through the wired status
// provider hook. With no hook wired the service state is reported unavailable.
func (e *RealEnv) ServiceStatus() ServiceStatus {
	serviceHookMu.RLock()
	provider := serviceStatusProvider
	serviceHookMu.RUnlock()
	if provider == nil {
		return ServiceStatus{Detail: "service status unavailable: no status provider wired (call setup.SetServiceStatusProvider)"}
	}
	return provider()
}
