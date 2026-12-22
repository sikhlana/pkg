// Package app assembles the release tool's fx graph. Every command builds its app from New, so they all share one graph
// and differ only in the runners, requests and config they add.
package app

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httprestclient"
	"go.saifmahmud.name/pkg/kernel"
	"go.saifmahmud.name/pkg/log"
	"go.saifmahmud.name/pkg/log/charm"

	"go.saifmahmud.name/pkg/tools/release/internal/githubclient"
	"go.saifmahmud.name/pkg/tools/release/internal/publish"
	"go.saifmahmud.name/pkg/tools/release/internal/vulncheck"
)

// Name is the program's name: its root command.
const Name = "release"

// New returns the program's kernel, logging as text, with no config of its own: the commands that need settings load
// them themselves.
func New() kernel.App {
	return kernel.New(kernel.Options{
		Format:      log.FormatText,
		TextHandler: charm.New,
		Shared:      Modules(),
	})
}

// Modules returns the graph every command shares: its two tiers. Nothing in them is built unless a command's runner
// asks for it.
func Modules() fx.Option {
	return fx.Options(
		InfrastructureModules(),
		DomainModules(),
	)
}

// InfrastructureModules returns the tier the domain builds on: the HTTP clients, GitHub's and the module proxy's, and
// the codecs they encode and decode through.
func InfrastructureModules() fx.Option {
	return fx.Options(
		httpclient.Module,
		httprestclient.Module,
		httpnegotiation.Module,
		githubclient.Module,
		publish.ProxyClient(),
	)
}

// DomainModules returns the domain tier, which knows nothing about how it's invoked: the implementations the runners
// take over the infrastructure's clients.
func DomainModules() fx.Option {
	return fx.Options(
		publish.Module,
		vulncheck.Module,
	)
}
