// Package githubclient provides the go-github client the release tool's GitHub adapters send through: over the
// httpclient client named [ClientName], authenticated with the github config section's token.
package githubclient

import (
	"fmt"
	"net/http"
	"time"

	"github.com/google/go-github/v93/github"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpclient"
)

// ClientName is the httpclient client go-github sends through.
const ClientName = "github"

// timeout bounds one GitHub request, from sending it to reading the end of the response.
const timeout = 30 * time.Second

// Config is the github config section: the repository the tool acts on, the token it acts with, and the workflow run
// it acts in.
type Config struct {
	// Token authenticates every request, such as the workflow's GITHUB_TOKEN.
	Token string `mapstructure:"token" validate:"required"`

	// Repository is the repository the tool acts on, as owner/name, such as the workflow's GITHUB_REPOSITORY.
	Repository string `mapstructure:"repository" validate:"required"`

	// ServerURL is the GitHub server the workflow runs on, such as the workflow's GITHUB_SERVER_URL. Unset outside
	// GitHub Actions.
	ServerURL string `mapstructure:"server_url"`

	// RunID is the workflow run, such as the workflow's GITHUB_RUN_ID. Unset outside GitHub Actions.
	RunID string `mapstructure:"run_id"`
}

// Module provides the *github.Client [New] builds, over the httpclient client named [ClientName]. Neither is built
// unless something injects the go-github client, so a command that never touches GitHub reads no token.
var Module = fx.Module("tools/release/internal/githubclient",
	httpclient.ProvideClient(ClientName, newSpec),
	fx.Provide(New),
)

// newSpec returns the httpclient client's Spec: no operator config, since GitHub is reached directly, and the
// timeout.
func newSpec() httpclient.Spec {
	return httpclient.Spec{Timeout: timeout}
}

// Params is what [New] takes from the graph.
type Params struct {
	fx.In

	// Client is the httpclient client named [ClientName].
	Client *http.Client `name:"httpclient:client:github"`

	Config Config
}

// New returns a go-github client sending through the httpclient client, authenticated with the token.
func New(p Params) (*github.Client, error) {
	client, err := github.NewClient(github.WithHTTPClient(p.Client), github.WithAuthToken(p.Config.Token))
	if err != nil {
		return nil, fmt.Errorf("creating GitHub client: %w", err)
	}

	return client, nil
}
