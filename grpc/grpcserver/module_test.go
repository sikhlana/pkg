package grpcserver_test

import (
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/grpc/grpcserver"
)

func TestInvalidNamesFailStartup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		opt  fx.Option
		want string
	}{
		{name: "server", opt: grpcserver.ProvideServer("grpc server", plain), want: `"grpc server"`},
		{name: "empty server", opt: grpcserver.ProvideServer("", plain), want: `""`},
		{
			name: "interceptor",
			opt:  grpcserver.ProvideInterceptor("grpc:v1", func() step { return step{} }),
			want: `"grpc:v1"`,
		},
		{name: "server with a capital", opt: grpcserver.ProvideServer("GRPC", plain), want: `"GRPC"`},
		{
			name: "interceptor with a dot, for no server",
			opt:  grpcserver.ProvideInterceptor("grpc.v1", func() step { return step{} }),
			want: `"grpc.v1"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			app := fx.New(fx.NopLogger, modules(), tt.opt)

			require.ErrorIs(t, app.Err(), grpcserver.ErrInvalidName)
			require.NotErrorIs(t, app.Err(), grpcserver.ErrUnknownServer)
			assert.Contains(t, app.Err().Error(), tt.want)
		})
	}
}

func TestInterceptorsForAnUnknownServerFailStartup(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(fx.NopLogger,
		modules(),
		grpcserver.ProvideServer("grpc", plain, func() *sites {
			calls.Add(1)

			return &sites{}
		}),
		grpcserver.ProvideInterceptor("grcp", func() step { return step{} }),
		fx.Invoke(func(servers) {}),
	)

	require.ErrorIs(t, app.Err(), grpcserver.ErrUnknownServer)
	assert.Contains(t, app.Err().Error(), `"grcp"`)
	assert.Zero(t, calls.Load(), "no server is built")
}
