package fxwiring_test

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

func TestForAcceptsModuleNames(t *testing.T) {
	t.Parallel()

	for _, module := range []string{"log", "redisclient", "telemetry/trace", "telemetry/trace/otlpgrpc", "v2"} {
		t.Run(module, func(t *testing.T) {
			t.Parallel()

			assert.NotPanics(t, func() { fxwiring.For(module) })
		})
	}
}

func TestForPanicsOnInvalidModuleNames(t *testing.T) {
	t.Parallel()

	for _, module := range []string{"", "Telemetry", "telemetry/", "/trace", "telemetry//trace", "a-b", "a_b", "a.b", "a b"} {
		t.Run(module, func(t *testing.T) {
			t.Parallel()

			assert.PanicsWithValue(
				t,
				`fxwiring: For: invalid module name "`+module+`"`,
				func() { fxwiring.For(module) },
			)
		})
	}
}

func TestCheckNameAcceptsValidNames(t *testing.T) {
	t.Parallel()

	w := fxwiring.For("redisclient")

	for _, name := range []string{"orders-v1_2", "a", "0", "cache", "orders_eu-west"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.NoError(t, w.CheckName(name))
		})
	}
}

func TestCheckNameRejectsInvalidNames(t *testing.T) {
	t.Parallel()

	w := fxwiring.For("redisclient")

	for _, name := range []string{"", "grpc server", "Orders", "api.v1", "a:b", `a"b`, "café", "a/b"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := w.CheckName(name)

			require.ErrorIs(t, err, fxwiring.ErrInvalidName)
			assert.Equal(t, "invalid name: redisclient: "+strconv.Quote(name), err.Error())
		})
	}
}

func TestNameTag(t *testing.T) {
	t.Parallel()

	assert.Equal(t, `name:"redisclient:client:cache"`, fxwiring.For("redisclient").NameTag("client", "cache"))
	assert.Equal(t, `name:"telemetry/trace:provider:api"`, fxwiring.For("telemetry/trace").NameTag("provider", "api"))
}

func TestInstanceGroupTag(t *testing.T) {
	t.Parallel()

	assert.Equal(
		t,
		`group:"httpserver:middleware:api"`,
		fxwiring.For("httpserver").InstanceGroupTag("middleware", "api"),
	)
}
