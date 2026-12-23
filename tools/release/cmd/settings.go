package cmd

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configloader"

	"go.saifmahmud.name/pkg/tools/release/internal/app"
	"go.saifmahmud.name/pkg/tools/release/internal/githubclient"
	"go.saifmahmud.name/pkg/tools/release/internal/publish"
)

// settings is what publish and vulncheck load, each section provided on its own: github for the GitHub client, the
// repository and the run, and proxy for publish's announcements. Both commands load the whole of it, so one config file
// or one set of RELEASE_* variables serves both, and each uses the keys it needs.
type settings struct {
	fx.Out

	GitHub githubclient.Config `mapstructure:"github"`
	Proxy  publish.ProxyConfig `mapstructure:"proxy"`
}

// loadSettings loads settings under the app's name, so the variables are RELEASE_*, with the proxy section defaulting
// to [publish.DefaultProxyURL].
func loadSettings() fx.Option {
	return configloader.Provide(configloader.Options[settings]{
		Name:     app.Name,
		Defaults: settings{Proxy: publish.ProxyConfig{BaseURL: publish.DefaultProxyURL}},
	})
}
