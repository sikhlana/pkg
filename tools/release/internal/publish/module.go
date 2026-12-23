package publish

import (
	"github.com/google/go-github/v93/github"
	"go.uber.org/fx"
	"resty.dev/v3"

	"go.saifmahmud.name/pkg/tools/release/internal/githubclient"
)

// Module provides the runner's [Releases], a [GitHub] over the go-github client for the github section's repository,
// and its [Announcer], a [Proxy] over the httprestclient client named [ProxyClientName].
var Module = fx.Module("tools/release/internal/publish",
	fx.Provide(NewReleases, NewAnnouncer),
)

// ReleasesParams is what [NewReleases] takes from the graph.
type ReleasesParams struct {
	fx.In

	Client *github.Client
	Config githubclient.Config
}

// NewReleases returns a [GitHub] for the github section's repository, failing for one that isn't owner/name.
func NewReleases(p ReleasesParams) (Releases, error) {
	return NewGitHub(p.Client, p.Config.Repository)
}

// AnnouncerParams is what [NewAnnouncer] takes from the graph.
type AnnouncerParams struct {
	fx.In

	// Client is the httprestclient client named [ProxyClientName].
	Client *resty.Client `name:"httprestclient:client:proxy"`
}

// NewAnnouncer returns a [Proxy] sending through the client, with [DefaultProxyTimeout].
func NewAnnouncer(p AnnouncerParams) Announcer {
	return Proxy{Client: p.Client}
}
