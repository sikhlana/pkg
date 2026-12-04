package httphealth

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/fx"
)

// DefaultCheckTimeout bounds a check added without WithCheckTimeout.
const DefaultCheckTimeout = 5 * time.Second

// CheckGroup is the fx group tag New collects checks from. Add to it with ProvideCheck.
const CheckGroup = `group:"httphealth:check"`

// CheckFunc reports whether a dependency is healthy: nil when it is, an error saying why when it isn't. It runs under
// a context that ends at its timeout, and should return once that context ends.
type CheckFunc func(ctx context.Context) error

// Check is a named readiness check. A nil CheckFunc is left out.
type Check struct {
	Name      string
	Timeout   time.Duration
	CheckFunc CheckFunc
}

// timeout returns the check's timeout, or DefaultCheckTimeout when it's zero.
func (c Check) timeout() time.Duration {
	if c.Timeout == 0 {
		return DefaultCheckTimeout
	}

	return c.Timeout
}

// CheckOption sets a setting of a check ProvideCheck adds.
type CheckOption func(*Check)

// WithCheckTimeout sets how long the check may run before it counts as failed. Zero means DefaultCheckTimeout.
func WithCheckTimeout(d time.Duration) CheckOption {
	return func(c *Check) {
		c.Timeout = d
	}
}

// CheckNameTag returns the fx name tag ProvideCheck provides the CheckFunc of check name under.
func CheckNameTag(name string) string {
	return fmt.Sprintf(`name:"httphealth:check:%s"`, name)
}

// ProvideCheck adds the check name to CheckGroup, running the CheckFunc constructor returns, optionally with an error.
// The constructor can take any dependency from the graph, and it runs, building them, only in a command that serves
// the probes: one that runs the health server or builds the Handler for a server of its own. A constructor
// returning a nil CheckFunc leaves the check out. A name added twice fails startup with fx's error naming the tag, and
// an invalid name with ErrInvalidName.
func ProvideCheck(name string, constructor any, opts ...CheckOption) fx.Option {
	if err := checkName(name); err != nil {
		return fx.Error(err)
	}

	check := Check{Name: name}

	for _, opt := range opts {
		if opt != nil {
			opt(&check)
		}
	}

	return fx.Module(
		"httphealth",
		fx.Provide(fx.Annotate(constructor, fx.ResultTags(CheckNameTag(name)))),
		fx.Provide(fx.Annotate(
			func(f CheckFunc) Check {
				check.CheckFunc = f

				return check
			},
			fx.ParamTags(CheckNameTag(name)),
			fx.ResultTags(CheckGroup),
		)),
	)
}
