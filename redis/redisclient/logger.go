package redisclient

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/logging"
	"go.uber.org/fx"
)

// go-redis takes its logger through redis.SetLogger, process-wide. Routing it to the app's logger needs this
// package-level registry, a deliberate exception to the no-global-mutable-state rule; docs/data-clients.md says why.
// Every install forwards to the most recently installed logger still installed, so two apps in one process don't
// fight over it.
var (
	// installsMu guards installs.
	installsMu sync.Mutex

	// installs holds every installed logger, oldest first. The last one is current.
	installs []*install

	// current is the last entry in installs, nil while it's empty, read without the lock by the forwarder.
	current atomic.Pointer[install]
)

// install is one InstallLogger call. Its address identifies it, so one logger can be installed twice.
type install struct {
	logger *slog.Logger
}

// InstallLogger sends go-redis's own log output, the errors its pools and background work report beside the ones
// commands return, to logger at Warn. go-redis's logger is process-wide, so it forwards to the most recently installed
// logger that hasn't been uninstalled, and once none is left, go-redis's own default logger, on standard error, is put
// back. go-redis has no getter, so a logger the app set through redis.SetLogger before, or logging.Disable, isn't
// restored: it's replaced by that default.
// A nil logger discards. Module installs the app's logger while the app runs; an app built without fx calls it itself.
//
// The returned uninstall function removes logger, so records go back to the logger installed before it if that one
// is still installed. Calling it again does nothing.
func InstallLogger(logger *slog.Logger) func() {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	entry := &install{logger: logger}

	installsMu.Lock()

	// The process-wide setter, the reason for the package-level registry: go-redis takes its logger no other way.
	redis.SetLogger(forwarder{})

	installs = append(installs, entry)
	current.Store(entry)
	installsMu.Unlock()

	var once sync.Once

	return func() {
		once.Do(func() { uninstall(entry) })
	}
}

// uninstall removes entry from installs and makes the last remaining one current, or puts go-redis's default logger
// back when none remains.
func uninstall(entry *install) {
	installsMu.Lock()
	defer installsMu.Unlock()

	installs = slices.DeleteFunc(installs, func(e *install) bool { return e == entry })

	if len(installs) == 0 {
		current.Store(nil)
		logging.Enable()

		return
	}

	current.Store(installs[len(installs)-1])
}

// forwarder is the go-redis logger InstallLogger sets: it hands each line to the current logger. A line logged in the
// instant between the last uninstall and go-redis's default being put back is dropped.
type forwarder struct{}

// Printf logs the line format and v make.
func (forwarder) Printf(ctx context.Context, format string, v ...any) {
	if entry := current.Load(); entry != nil {
		entry.logger.LogAttrs(ctx, slog.LevelWarn, "redis client", slog.String("text", fmt.Sprintf(format, v...)))
	}
}

// loggerInstall is what Module provides once it has appended the hook that installs the app's logger. ProvideClient's
// clients depend on it, optionally, so with Module listed the logger is installed before they're pinged and
// uninstalled after they're closed, and an app that provides the Provider another way installs nothing.
type loggerInstall struct{}

// loggerInstallParams is newLoggerInstall's input.
type loggerInstallParams struct {
	fx.In

	Lifecycle fx.Lifecycle
	Logger    *slog.Logger `optional:"true"`
}

// newLoggerInstall appends a hook that installs p.Logger with InstallLogger on start and uninstalls it on stop. With no
// logger in the graph it installs nothing, and go-redis's own default applies.
func newLoggerInstall(p loggerInstallParams) loggerInstall {
	if p.Logger == nil {
		return loggerInstall{}
	}

	var uninstallLogger func()

	p.Lifecycle.Append(fx.Hook{
		OnStart: func(context.Context) error {
			uninstallLogger = InstallLogger(p.Logger)

			return nil
		},
		OnStop: func(context.Context) error {
			uninstallLogger()

			return nil
		},
	})

	return loggerInstall{}
}
