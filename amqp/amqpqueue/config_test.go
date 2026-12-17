package amqpqueue_test

import (
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
	"go.saifmahmud.name/pkg/amqp/amqpqueue"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/queue"
)

// keys returns the config key of every *configvalidator.Error joined in err.
func keys(err error) []string {
	var got []string

	for _, e := range leaves(err) {
		got = append(got, e.Key)
	}

	return got
}

// leaves returns every *configvalidator.Error in err's tree.
func leaves(err error) []*configvalidator.Error {
	if e, ok := err.(*configvalidator.Error); ok { //nolint:errorlint // A leaf is matched exactly; the tree is walked below.
		return []*configvalidator.Error{e}
	}

	var out []*configvalidator.Error

	switch u := err.(type) { //nolint:errorlint // Unwrapping one level at a time is the walk.
	case interface{ Unwrap() []error }:
		for _, child := range u.Unwrap() {
			out = append(out, leaves(child)...)
		}
	case interface{ Unwrap() error }:
		out = append(out, leaves(u.Unwrap())...)
	}

	return out
}

func TestInvalidSectionIsReportedUnderAMQP(t *testing.T) {
	t.Parallel()

	backend := newBackend(t, amqpqueue.Config{}, amqpqueue.Settings{}, nil)

	_, err := backend.OpenSender(t.Context())

	require.Error(t, err)
	assert.ElementsMatch(t, []string{"amqp.client.addrs", "amqp.client.user"}, keys(err))
}

func TestInvalidSectionFailsStartup(t *testing.T) {
	t.Parallel()

	app := fx.New(fx.NopLogger,
		queue.Module,
		fx.Supply(queue.Config{Mode: "amqp"}, amqpqueue.Config{}),
		amqpclient.Module,
		amqpqueue.Module,
		fx.Invoke(func(queue.Sender) {}),
	)

	require.NoError(t, app.Err())

	err := app.Start(t.Context())

	require.Error(t, err)
	assert.Contains(t, keys(err), "amqp.client.addrs")
}

func TestUnselectedBackendMakesNoConnection(t *testing.T) {
	t.Parallel()

	var builds atomic.Int32

	app := fx.New(fx.NopLogger,
		queue.Module,
		queue.ProvideLocal(),
		queue.ProvideRunner(),
		fx.Supply(queue.Config{Mode: "local"}, amqpqueue.Config{}, counting(&builds)),
		amqpqueue.Module,
		fx.Invoke(func(queue.Sender) {}),
	)

	require.NoError(t, app.Err())
	require.NoError(t, app.Start(t.Context()))
	require.NoError(t, app.Stop(t.Context()))
	assert.Zero(t, builds.Load(), "an empty, unselected section is never validated or connected")
}

func TestRetryTiersAreNotConfigKeys(t *testing.T) {
	t.Parallel()

	keys := configKeys(reflect.TypeFor[amqpqueue.Config](), "amqp")

	assert.Contains(t, keys, "amqp.client.addrs")
	assert.NotContains(t, keys, "amqp.retry_tiers")
}
