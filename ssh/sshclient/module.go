package sshclient

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires sshclient into fx.
var wiring = fxwiring.For("sshclient")

// Module provides the [Provider], over the app's *slog.Logger when it has one. It connects nothing itself, and
// registers no hook: whoever calls the Provider closes the client it returns.
var Module = wiring.Module(
	fx.Provide(NewProvider),
)
