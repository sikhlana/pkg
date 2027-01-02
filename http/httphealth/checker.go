package httphealth

import (
	"context"
	"fmt"
	"net/http"
	"sync"

	"github.com/hellofresh/health-go/v5"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpserver"
)

// instrumentation names the tracer readiness spans come from.
const instrumentation = "go.saifmahmud.name/pkg/http/httphealth"

// Checker measures readiness: it runs every check, one at a time, each within its timeout. Build it with New. It's
// safe for concurrent use; concurrent measurements wait for each other.
type Checker struct {
	health *health.Health

	// followed, set under fx, holds the servers the command runs; the first measurement follows them.
	followed  *followed
	once      sync.Once
	followErr error
}

// Params is New's input.
type Params struct {
	fx.In

	// Checks are the app's readiness checks: CheckGroup under fx. A check with a nil CheckFunc is left out.
	Checks []Check `group:"httphealth:check"`

	// ComponentName and ComponentVersion are reported in every readiness body. Empty when unset.
	ComponentName    string `name:"httphealth:component_name"    optional:"true"`
	ComponentVersion string `name:"httphealth:component_version" optional:"true"`

	// Tracing records a span for every measurement, with a child span per check, through TracerProvider.
	Tracing bool `name:"httphealth:tracing" optional:"true"`

	// TracerProvider traces the checks when Tracing is on. It's required then: New fails with ErrNoTracerProvider
	// without one.
	TracerProvider trace.TracerProvider `optional:"true"`
}

// New returns a Checker running p's checks; Follow adds the servers it watches. It returns ErrNoTracerProvider when
// tracing is on with no tracer provider.
func New(p Params) (*Checker, error) {
	opts := []health.Option{
		health.WithSystemInfo(),
		health.WithMaxConcurrent(1),
		health.WithComponent(health.Component{Name: p.ComponentName, Version: p.ComponentVersion}),
	}

	if p.Tracing {
		if p.TracerProvider == nil {
			return nil, ErrNoTracerProvider
		}

		opts = append(opts, health.WithTracerProvider(p.TracerProvider, instrumentation))
	}

	for _, c := range p.Checks {
		if c.CheckFunc == nil {
			continue
		}

		opts = append(opts, health.WithChecks(c.config()))
	}

	h, err := health.New(opts...)
	if err != nil {
		return nil, fmt.Errorf("building health checks: %w", err)
	}

	return &Checker{health: h}, nil
}

// Follow adds a check named httpserver:<name> for each server in running, failing unless the server reports itself
// ready, so readiness fails before it serves and from the moment it starts draining. Under fx, the Checker follows
// httpserver.RunningGroup on its first measurement; call it yourself only for a Checker built without fx, before
// serving probes. It returns health-go's error for a server name already followed.
func (c *Checker) Follow(running ...httpserver.Running) error {
	for _, r := range running {
		err := c.health.Register(Check{
			Name:      "httpserver:" + r.Name,
			CheckFunc: func(context.Context) error { return r.Server.Ready() },
		}.config())
		if err != nil {
			return fmt.Errorf("following server %q: %w", r.Name, err)
		}
	}

	return nil
}

// readiness returns the readiness handler: it follows the servers the Module collected on the first request, then
// measures. Under fx every invoke has run before the app starts, so the collected servers are complete by the first
// probe. A failure to follow them, which a name repeated in the group would cause, answers 500 with the error.
func (c *Checker) readiness() http.Handler {
	measure := c.health.Handler()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.once.Do(func() {
			if c.followed != nil {
				c.followErr = c.Follow(c.followed.running...)
			}
		})

		if c.followErr != nil {
			http.Error(w, c.followErr.Error(), http.StatusInternalServerError)

			return
		}

		measure.ServeHTTP(w, r)
	})
}

// config returns the health-go check that runs c under a context ending at its timeout. health-go abandons a check
// that runs out of time without cancelling it, so the context is what stops one that honours it.
func (c Check) config() health.Config {
	timeout := c.timeout()

	return health.Config{
		Name:    c.Name,
		Timeout: timeout,
		Check: func(ctx context.Context) error {
			ctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()

			return c.CheckFunc(ctx)
		},
	}
}
