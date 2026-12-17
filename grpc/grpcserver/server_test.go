package grpcserver_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"go.saifmahmud.name/pkg/grpc/grpcserver"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/kernelrun"
)

func TestServicesFromTheGraphAreServed(t *testing.T) {
	t.Parallel()

	s := started(t, grpcserver.ProvideServer("grpc", plain,
		func() *sites { return &sites{} },
		func() users { return users{} },
		func() grpcserver.Service { return nil },
	))

	conn := h2c(t, serving(t, s.GRPC))

	site, err := get(t.Context(), conn, "acme")
	require.NoError(t, err, "served over prior-knowledge HTTP/2 without TLS")
	assert.Equal(t, "acme", site.GetName())

	var user LookupResponse

	require.NoError(t, conn.Invoke(t.Context(), UsersServiceLookupProcedure, &LookupRequest{Name: "ada"}, &user))
	assert.Equal(t, "user ada", user.GetName())
}

func TestAServiceListedForTwoServersIsBuiltForEach(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	newSites := func() *sites {
		calls.Add(1)

		return &sites{}
	}

	s := started(t,
		grpcserver.ProvideServer("grpc", plain, newSites),
		grpcserver.ProvideServer("admin", plain, newSites),
	)

	assert.NotNil(t, s.GRPC)
	assert.NotNil(t, s.Admin)
	assert.Equal(t, int32(2), calls.Load())
}

func TestProvideServerBuildsNothingWhenUnused(t *testing.T) {
	t.Parallel()

	var specCalls, serviceCalls atomic.Int32

	app := fxtest.New(t,
		modules(),
		grpcserver.ProvideServer("grpc",
			func() grpcserver.Spec {
				specCalls.Add(1)

				return plain()
			},
			func() *sites {
				serviceCalls.Add(1)

				return &sites{}
			},
		),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Zero(t, specCalls.Load())
	assert.Zero(t, serviceCalls.Load())
}

func TestTheSameServiceTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	app := fx.New(fx.NopLogger,
		modules(),
		grpcserver.ProvideServer("grpc", plain, func() *sites { return &sites{} }, func() *sites { return &sites{} }),
		fx.Invoke(func(servers) {}),
	)

	require.ErrorIs(t, app.Err(), grpcserver.ErrServiceRegistration)
	assert.Contains(t, app.Err().Error(), `building grpc server "grpc"`)
	assert.Contains(t, app.Err().Error(), "acme.v1.SitesService")
}

func TestProvideServerRejectsAConstructorThatIsntAService(t *testing.T) {
	t.Parallel()

	app := fx.New(fx.NopLogger,
		modules(),
		grpcserver.ProvideServer("grpc", plain, http.NotFoundHandler),
	)

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), "http.Handler")
}

func TestInterceptorsFromTheGraphRunInOrder(t *testing.T) {
	t.Parallel()

	tr := &trail{}

	s := started(t,
		fx.Supply(tr),
		grpcserver.ProvideServer("grpc", plain, traced),
		grpcserver.ProvideServer("admin", plain),
		grpcserver.ProvideInterceptor("grpc", func(tr *trail) orderedStep {
			return orderedStep{name: "auth", trail: tr, order: 10}
		}),
		grpcserver.ProvideInterceptor("grpc", func(tr *trail) step { return step{name: "logging", trail: tr} }),
		grpcserver.ProvideInterceptor("grpc", func() grpcserver.Interceptor { return nil }),
		grpcserver.ProvideInterceptor("admin", func(tr *trail) step { return step{name: "admin", trail: tr} }),
	)

	_, err := get(t.Context(), h2c(t, serving(t, s.GRPC)), "acme")
	require.NoError(t, err)

	assert.Equal(t, []string{"logging", "auth", "handler"}, tr.all(), "admin's interceptor doesn't run on grpc")
}

func TestHTTPServerMiddlewareWrapsTheServer(t *testing.T) {
	t.Parallel()

	s := started(t,
		grpcserver.ProvideServer("grpc", plain, func() *sites { return &sites{} }),
		httpserver.ProvideMiddleware("grpc", func() httpserver.Middleware {
			return httpserver.MiddlewareFunc(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
				w.Header().Set("X-Outer", "yes")
				next.ServeHTTP(w, r)
			})
		}),
	)

	var (
		res    GetResponse
		header metadata.MD
	)

	err := h2c(t, serving(t, s.GRPC)).Invoke(t.Context(), SitesServiceGetProcedure, &GetRequest{Name: "acme"}, &res,
		grpc.Header(&header))
	require.NoError(t, err)
	assert.Equal(t, []string{"yes"}, header.Get("X-Outer"))
}

func TestTheServerRunsThroughHTTPServersRunner(t *testing.T) {
	t.Parallel()

	var got string

	probe := kernelrun.ProvideRunner("probe", func(s servers) kernelrun.Func {
		return func(ctx context.Context) error {
			conn, err := grpc.NewClient(
				s.GRPC.Addr().String(),
				grpc.WithTransportCredentials(insecure.NewCredentials()),
			)
			if err != nil {
				return err
			}

			defer conn.Close()

			res, err := get(ctx, conn, "acme")
			if err != nil {
				return err
			}

			got = res.GetName()

			return nil
		}
	})

	err := kernelrun.Run(t.Context(), kernelrun.Options{StopTimeout: 5 * time.Second},
		modules(),
		grpcserver.ProvideServer("grpc", plain, func() *sites { return &sites{} }),
		httpserver.ProvideRunner("grpc"),
		probe,
	)

	require.NoError(t, err)
	assert.Equal(t, "acme", got)
}

func TestTheServersNameIsOnItsRecords(t *testing.T) {
	t.Parallel()

	rec := newRecorder()

	var s servers

	app := fxtest.New(t,
		httpserver.Module,
		grpcserver.Module,
		fx.Supply(slog.New(rec)),
		grpcserver.ProvideServer("grpc", plain, func() *sites { return failWith(errors.New("boom")) }),
		fx.Invoke(func(got servers) { s = got }),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	_, err := get(t.Context(), h2c(t, serving(t, s.GRPC)), "fail")
	require.Error(t, err)

	logged := rec.atError()
	require.Len(t, logged, 1)
	assert.Equal(t, "grpc", logged[0].Attrs["server"])
}

func TestProvideServerRejectsAConstructorReturningTheConfig(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	app := fx.New(fx.NopLogger,
		modules(),
		grpcserver.ProvideServer("grpc", func() grpcserver.Config {
			calls.Add(1)

			return plain().Config
		}),
	)

	require.ErrorIs(t, app.Err(), grpcserver.ErrInvalidBuild)
	assert.Contains(t, app.Err().Error(), `"grpc"`)
	assert.Zero(t, calls.Load())
}

func TestProvideServerFailsOnANegativeSetting(t *testing.T) {
	t.Parallel()

	app := fx.New(fx.NopLogger,
		modules(),
		grpcserver.ProvideServer("grpc", func() grpcserver.Spec {
			spec := plain()
			spec.MaxMessageSize = -1

			return spec
		}, func() *sites { return &sites{} }),
		fx.Invoke(func(servers) {}),
	)

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), `building grpc server "grpc"`)
	assert.Contains(t, app.Err().Error(), "Settings.MaxMessageSize")
}

func TestHTTPServersSettingsReachTheServer(t *testing.T) {
	t.Parallel()

	s := started(t, grpcserver.ProvideServer("grpc", func() grpcserver.Spec {
		spec := plain()
		spec.DrainDelay = time.Second

		return spec
	}, func() *sites { return &sites{} }))

	r := serving(t, s.GRPC)
	conn := h2c(t, r)

	r.stop()

	time.Sleep(300 * time.Millisecond)

	site, err := get(t.Context(), conn, "acme")
	require.NoError(t, err, "answered within the drain delay")
	assert.Equal(t, "acme", site.GetName())
	require.NoError(t, r.wait(t))
}
