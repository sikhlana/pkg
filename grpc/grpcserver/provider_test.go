package grpcserver_test

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/grpcreflect/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/reflect/protoreflect"

	"go.saifmahmud.name/pkg/config/configsize"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/grpc/grpcserver"
)

// answerProto is a SitesService whose Get answers with the HTTP protocol the call was served over.
func answerProto() *sites {
	return &sites{get: func(ctx context.Context, _ *GetRequest) (*GetResponse, error) {
		info, _ := connecthttp.ServerInfoForContext(ctx)

		return &GetResponse{Name: info.RequestProto()}, nil
	}}
}

func TestPlainGRPCClientWithoutTLS(t *testing.T) {
	t.Parallel()

	r := serve(t, plain(), []grpcserver.Service{answerProto()})

	res, err := get(t.Context(), h2c(t, r), "acme")
	require.NoError(t, err)
	assert.Equal(t, "HTTP/2.0", res.GetName())
}

func TestPlainGRPCClientWithTLS(t *testing.T) {
	t.Parallel()

	ca := newAuthority(t)
	cfg := plain()
	cfg.TLS = ca.serverTLS(t, t.TempDir())

	r := serve(t, cfg, []grpcserver.Service{answerProto()})

	res, err := get(t.Context(), dial(t, r.addr(), ca.clientTLS()), "acme")
	require.NoError(t, err)
	assert.Equal(t, "HTTP/2.0", res.GetName(), "negotiated through ALPN")
}

func TestConnectOverHTTP1(t *testing.T) {
	t.Parallel()

	r := serve(t, plain(), []grpcserver.Service{answerProto()})

	res, err := connectClient(r).Get(t.Context(), &GetRequest{Name: "acme"})
	require.NoError(t, err)
	assert.Equal(t, "HTTP/1.1", res.GetName())
}

func TestServerStream(t *testing.T) {
	t.Parallel()

	r := serve(t, plain(), []grpcserver.Service{&sites{
		watch: func(_ context.Context, _ *WatchRequest, stream SitesServiceWatchServerStream) error {
			for n := range int32(3) {
				if err := stream.Send(&WatchResponse{Sequence: n + 1}); err != nil {
					return err
				}
			}

			return nil
		},
	}})

	stream, err := watch(t.Context(), h2c(t, r))
	require.NoError(t, err)

	got, err := receiveAll(stream)
	require.NoError(t, err, "the stream ends with status OK")
	assert.Equal(t, []int32{1, 2, 3}, got)
}

func TestServesEveryServiceGiven(t *testing.T) {
	t.Parallel()

	r := serve(t, plain(), []grpcserver.Service{&sites{}, nil, (*sites)(nil), users{}})
	conn := h2c(t, r)

	site, err := get(t.Context(), conn, "acme")
	require.NoError(t, err)
	assert.Equal(t, "acme", site.GetName())

	var user LookupResponse

	require.NoError(t, conn.Invoke(t.Context(), UsersServiceLookupProcedure, &LookupRequest{Name: "ada"}, &user))
	assert.Equal(t, "user ada", user.GetName())
}

func TestMessagesOverTheLimitAreRefused(t *testing.T) {
	t.Parallel()

	var called atomic.Bool

	cfg := plain()
	cfg.MaxMessageSize = 1024

	r := serve(t, cfg, []grpcserver.Service{&sites{get: func(_ context.Context, req *GetRequest) (*GetResponse, error) {
		called.Store(true)

		return &GetResponse{Name: req.GetName()}, nil
	}}})
	conn := h2c(t, r)

	var res GetResponse

	err := conn.Invoke(t.Context(), SitesServiceGetProcedure, &GetRequest{Padding: make([]byte, 2048)}, &res)

	code, _ := codeOf(t, err)
	assert.Equal(t, codes.ResourceExhausted, code)
	assert.False(t, called.Load(), "the handler isn't called")

	_, err = get(t.Context(), conn, "small")
	require.NoError(t, err, "a message under the limit is served")
}

func TestMessageLimitIsASize(t *testing.T) {
	t.Parallel()

	cfg, err := load(t, "grpc:\n  host: 127.0.0.1\n  shutdown_timeout: 1s\n  max_message_size: 1KiB\n")
	require.NoError(t, err)
	require.Equal(t, configsize.KiB, cfg.GRPC.MaxMessageSize)

	var called atomic.Bool

	r := serve(
		t,
		cfg.GRPC,
		[]grpcserver.Service{&sites{get: func(_ context.Context, req *GetRequest) (*GetResponse, error) {
			called.Store(true)

			return &GetResponse{Name: req.GetName()}, nil
		}}},
	)

	var res GetResponse

	err = h2c(t, r).Invoke(t.Context(), SitesServiceGetProcedure, &GetRequest{Padding: make([]byte, 2048)}, &res)

	code, _ := codeOf(t, err)
	assert.Equal(t, codes.ResourceExhausted, code)
	assert.False(t, called.Load(), "the handler isn't called")
}

func TestMessagesUpToTheDefaultLimitAreServed(t *testing.T) {
	t.Parallel()

	r := serve(t, plain(), []grpcserver.Service{&sites{}})
	conn := h2c(t, r)

	var res GetResponse

	padding := make([]byte, grpcserver.DefaultMaxMessageSize-64)

	require.NoError(t, conn.Invoke(t.Context(), SitesServiceGetProcedure, &GetRequest{Padding: padding}, &res))

	err := conn.Invoke(t.Context(), SitesServiceGetProcedure,
		&GetRequest{Padding: make([]byte, grpcserver.DefaultMaxMessageSize)}, &res)

	code, _ := codeOf(t, err)
	assert.Equal(t, codes.ResourceExhausted, code)
}

func TestUnknownProceduresAreUnimplemented(t *testing.T) {
	t.Parallel()

	r := serve(t, plain(), []grpcserver.Service{&sites{}})
	conn := h2c(t, r)

	for _, procedure := range []string{"/acme.v1.SitesService/Missing", "/acme.v1.MissingService/Get"} {
		var res GetResponse

		err := conn.Invoke(t.Context(), procedure, &GetRequest{}, &res)

		code, _ := codeOf(t, err)
		assert.Equal(t, codes.Unimplemented, code, procedure)
	}
}

func TestUnknownMethodOfAServedServiceRunsTheInterceptors(t *testing.T) {
	t.Parallel()

	var seen atomic.Value

	r := serve(t, plain(), []grpcserver.Service{&sites{}}, grpcserver.WithInterceptors(
		grpcserver.InterceptorFunc(func(next connect.ServerFunc) connect.ServerFunc {
			return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
				seen.Store(spec.Procedure)

				return next(ctx, spec, stream)
			}
		}),
	))

	var res GetResponse

	err := h2c(t, r).Invoke(t.Context(), "/acme.v1.SitesService/Missing", &GetRequest{}, &res)

	code, _ := codeOf(t, err)
	assert.Equal(t, codes.Unimplemented, code)
	assert.Equal(t, "/acme.v1.SitesService/Missing", seen.Load())
}

func TestTheSameServiceTwiceFailsTheBuild(t *testing.T) {
	t.Parallel()

	_, err := grpcserver.NewProvider(grpcserver.ProviderParams{})(plain(), []grpcserver.Service{&sites{}, &sites{}})

	require.ErrorIs(t, err, grpcserver.ErrServiceRegistration)
	assert.Contains(t, err.Error(), "acme.v1.SitesService")
}

// broken is a Service built without the handler it registers, so registering it dereferences a nil pointer.
type broken struct {
	sites *sites
}

func (b broken) Register(srv *connect.Server) {
	RegisterSitesServiceHandler(srv, b.sites.UnimplementedSitesServiceHandler)
}

func TestAPanicWhileRegisteringFailsTheBuild(t *testing.T) {
	t.Parallel()

	_, err := grpcserver.NewProvider(grpcserver.ProviderParams{})(plain(), []grpcserver.Service{broken{}})

	require.ErrorIs(t, err, grpcserver.ErrServiceRegistration)

	_, isRuntime := errors.AsType[runtime.Error](err)
	assert.True(t, isRuntime, "carries the panic: %v", err)
	assert.Contains(t, err.Error(), "grpcserver_test.broken")
}

func TestAnInvalidConfigFailsTheBuild(t *testing.T) {
	t.Parallel()

	cfg := plain()
	cfg.MaxCallDuration = -1

	_, err := grpcserver.NewProvider(grpcserver.ProviderParams{})(cfg, nil)

	violations, ok := errors.AsType[configvalidator.Errors](err)
	require.True(t, ok, "not a configvalidator.Errors: %v", err)
	assert.Len(t, violations, 1)
	assert.True(t, strings.HasPrefix(err.Error(), "validating config: "), err.Error())
}

func TestANilOptionIsSkipped(t *testing.T) {
	t.Parallel()

	r := serve(t, plain(), []grpcserver.Service{&sites{}}, nil, grpcserver.WithName("grpc"))

	_, err := get(t.Context(), h2c(t, r), "acme")
	require.NoError(t, err)
}

// reflectionClient returns a grpcreflect client of r speaking gRPC over prior-knowledge HTTP/2.
func reflectionClient(r *running) *grpcreflect.Client {
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)

	transport := connecthttp.NewTransport(
		&http.Client{Transport: &http.Transport{Protocols: protocols}},
		"http://"+r.addr(),
		connecthttp.WithGRPC(),
	)

	return grpcreflect.NewClient(connect.NewClient(transport))
}

func TestReflectionListsTheServedServices(t *testing.T) {
	t.Parallel()

	var seen atomic.Value

	cfg := plain()
	cfg.Reflection = true

	r := serve(t, cfg, []grpcserver.Service{&sites{}}, grpcserver.WithInterceptors(
		grpcserver.InterceptorFunc(func(next connect.ServerFunc) connect.ServerFunc {
			return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
				seen.Store(spec.Procedure)

				return next(ctx, spec, stream)
			}
		}),
	))

	stream := reflectionClient(r).NewStream(t.Context())
	t.Cleanup(func() { _ = stream.Close() })

	names, err := stream.ListServices()
	require.NoError(t, err)
	assert.Contains(t, names, protoreflect.FullName("acme.v1.SitesService"))
	assert.Equal(
		t,
		"/grpc.reflection.v1.ServerReflection/ServerReflectionInfo",
		seen.Load(),
		"through the interceptors",
	)

	files, err := stream.FileContainingSymbol("acme.v1.SitesService")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	assert.Equal(t, "acme/v1/services.proto", files[0].GetName(), "described from its generated descriptor")
}

func TestReflectionIsOffByDefault(t *testing.T) {
	t.Parallel()

	r := serve(t, plain(), []grpcserver.Service{&sites{}})

	stream := reflectionClient(r).NewStream(t.Context())
	t.Cleanup(func() { _ = stream.Close() })

	_, err := stream.ListServices()
	assert.Equal(t, connect.CodeUnimplemented, connect.CodeOf(err))
}

func TestAServiceRegisteringReflectionItselfFailsTheBuild(t *testing.T) {
	t.Parallel()

	cfg := plain()
	cfg.Reflection = true

	_, err := grpcserver.NewProvider(grpcserver.ProviderParams{})(cfg, []grpcserver.Service{
		grpcserver.RegisterFunc(func(s *connect.Server) { grpcreflect.Register(s) }),
	})

	require.ErrorIs(t, err, grpcserver.ErrServiceRegistration)
	assert.Contains(t, err.Error(), "grpc.reflection.v1.ServerReflection")
}
