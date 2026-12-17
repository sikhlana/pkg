package fxwiring_test

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// operatorConfig is the operator config a module checks names from.
type operatorConfig struct {
	Queues  map[string]struct{}
	Clients map[string]struct{}
}

func queueNames(c operatorConfig) []string {
	return slices.Collect(maps.Keys(c.Queues))
}

func clientNames(c operatorConfig) []string {
	return slices.Collect(maps.Keys(c.Clients))
}

func entries(names ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(names))

	for _, name := range names {
		m[name] = struct{}{}
	}

	return m
}

func TestUndeclaredNamesFailStartup(t *testing.T) {
	t.Parallel()

	app := failing(
		wiring.Declare("queue", "orders"),
		wiring.Declare("queue", "emails"),
		fx.Supply(operatorConfig{Queues: entries("renders", "orders", "audits")}),
		wiring.CheckNames("queue", "queues", queueNames),
	)

	require.ErrorIs(t, app.Err(), fxwiring.ErrUndeclared)

	joined, ok := errors.AsType[interface {
		error
		Unwrap() []error
	}](app.Err())
	require.True(t, ok)

	errs := joined.Unwrap()
	require.Len(t, errs, 2)

	for _, err := range errs {
		require.ErrorIs(t, err, fxwiring.ErrUndeclared)
	}

	require.EqualError(
		t,
		errs[0],
		"undeclared name: test: queues.audits names no declared queue; declared: emails, orders",
	)
	require.EqualError(
		t,
		errs[1],
		"undeclared name: test: queues.renders names no declared queue; declared: emails, orders",
	)
}

func TestUndeclaredNameWithNothingDeclared(t *testing.T) {
	t.Parallel()

	app := failing(
		fx.Supply(operatorConfig{Queues: entries("orders")}),
		wiring.CheckNames("queue", "queues", queueNames),
	)

	require.ErrorIs(t, app.Err(), fxwiring.ErrUndeclared)
	assert.ErrorContains(t, app.Err(), "undeclared name: test: queues.orders names no declared queue; none declared")
}

func TestUndeclaredNameCheckRunsBeforeStart(t *testing.T) {
	t.Parallel()

	app := failing(
		fx.Supply(operatorConfig{Queues: entries("orders")}),
		wiring.CheckNames("queue", "queues", queueNames),
	)

	// The app is never started, so this is fx.New's error: a check run from a start hook would leave it nil.
	require.ErrorIs(t, app.Err(), fxwiring.ErrUndeclared)
}

func TestNameDeclaredTwiceCountsOnce(t *testing.T) {
	t.Parallel()

	app := fxtest.New(t,
		wiring.Declare("queue", "orders"),
		wiring.Declare("queue", "orders"),
		fx.Supply(operatorConfig{Queues: entries("orders")}),
		wiring.CheckNames("queue", "queues", queueNames),
	)
	app.RequireStart()
	app.RequireStop()

	failed := failing(
		wiring.Declare("queue", "orders"),
		wiring.Declare("queue", "orders"),
		fx.Supply(operatorConfig{Queues: entries("renders")}),
		wiring.CheckNames("queue", "queues", queueNames),
	)

	assert.ErrorContains(t, failed.Err(), "queues.renders names no declared queue; declared: orders")
}

func TestInstancesCountAsDeclared(t *testing.T) {
	t.Parallel()

	app := fxtest.New(t,
		wiring.Instance("cache", specOf("one"), buildPlain),
		fx.Supply(operatorConfig{Clients: entries("cache")}),
		wiring.CheckNames("instance", "clients", clientNames),
	)
	app.RequireStart()
	app.RequireStop()
}

func TestInstancesCountAsDeclaredUnderTheirKind(t *testing.T) {
	t.Parallel()

	app := fxtest.New(t,
		wiring.Instance("orders", specOf("one"), buildPlain, fxwiring.Kind("queue")),
		fx.Supply(operatorConfig{Queues: entries("orders")}),
		wiring.CheckNames("queue", "queues", queueNames),
	)
	app.RequireStart()
	app.RequireStop()

	failed := failing(
		wiring.Instance("orders", specOf("one"), buildPlain, fxwiring.Kind("queue")),
		fx.Supply(operatorConfig{Clients: entries("orders")}),
		wiring.CheckNames("instance", "clients", clientNames),
	)

	assert.ErrorIs(t, failed.Err(), fxwiring.ErrUndeclared)
}

func TestDeclaredNamesAreKeptPerKindAndModule(t *testing.T) {
	t.Parallel()

	app := failing(
		wiring.Declare("job", "orders"),
		fxwiring.For("other").Declare("queue", "orders"),
		fx.Supply(operatorConfig{Queues: entries("orders")}),
		wiring.CheckNames("queue", "queues", queueNames),
	)

	assert.ErrorContains(t, app.Err(), "queues.orders names no declared queue; none declared")
}

func TestCheckNamesFailsWithItsConstructorsError(t *testing.T) {
	t.Parallel()

	errNames := errors.New("reading names")

	app := failing(wiring.CheckNames("queue", "queues", func() ([]string, error) { return nil, errNames }))

	require.ErrorIs(t, app.Err(), errNames)
}

func TestCheckNamesOfTheWrongShapeFailsStartup(t *testing.T) {
	t.Parallel()

	names := map[string]struct {
		names any
		got   string
	}{
		"nil":        {nil, "<nil>"},
		"not a func": {[]string{"orders"}, "[]string"},
		"the config map": {
			func(c operatorConfig) map[string]struct{} { return c.Queues },
			"func(fxwiring_test.operatorConfig) map[string]struct {}",
		},
		"no result":     {func() {}, "func()"},
		"only an error": {func() error { return nil }, "func() error"},
		"two values":    {func() ([]string, []string) { return nil, nil }, "func() ([]string, []string)"},
	}

	for name, tc := range names {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := failing(
				fx.Supply(operatorConfig{Queues: entries("orders")}),
				wiring.CheckNames("queue", "queues", tc.names),
			)

			require.ErrorIs(t, app.Err(), fxwiring.ErrInvalidBuild)
			assert.EqualError(t, app.Err(), "invalid build: test: names of queues is "+tc.got+
				", not a constructor returning []string, optionally followed by an error")
		})
	}
}

func TestDeclareFailsStartupOnAnInvalidName(t *testing.T) {
	t.Parallel()

	app := failing(wiring.Declare("queue", "Orders"))

	require.ErrorIs(t, app.Err(), fxwiring.ErrInvalidName)
	assert.ErrorContains(t, app.Err(), `invalid name: test: "Orders"`)
}

func TestDeclarePanicsOnAnInvalidKind(t *testing.T) {
	t.Parallel()

	assert.PanicsWithValue(
		t,
		`fxwiring: Declare: invalid kind "queue:x"`,
		func() { wiring.Declare("queue:x", "orders") },
	)
}

func TestCheckNamesPanicsOnAnInvalidKind(t *testing.T) {
	t.Parallel()

	assert.PanicsWithValue(
		t,
		`fxwiring: CheckNames: invalid kind ""`,
		func() { wiring.CheckNames("", "queues", queueNames) },
	)
}
