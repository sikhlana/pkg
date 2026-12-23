package vulncheck

import (
	"github.com/google/go-github/v93/github"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/tools/release/internal/githubclient"
)

// Module provides the runner's [Tracker], a [GitHub] over the go-github client for the github section's repository.
var Module = fx.Module("tools/release/internal/vulncheck",
	fx.Provide(NewTracker),
)

// TrackerParams is what [NewTracker] takes from the graph.
type TrackerParams struct {
	fx.In

	Client *github.Client
	Config githubclient.Config
}

// NewTracker returns a [GitHub] for the github section's repository, failing for one that isn't owner/name.
func NewTracker(p TrackerParams) (Tracker, error) {
	return NewGitHub(p.Client, p.Config.Repository)
}
