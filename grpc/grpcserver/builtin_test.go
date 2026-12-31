package grpcserver_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	otelcodes "go.opentelemetry.io/otel/codes"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"

	"go.saifmahmud.name/pkg/grpc/grpcserver"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpserver/requestinfo"
)

// drainedMessage is the message a stream ended by its server's shutdown carries.
const drainedMessage = "server shutting down"

// sendForever is a Watch handler that signals entered, then sends a message every 10ms until its context ends, and
// returns its context's error.
func sendForever(entered chan<- struct{}) func(context.Context, *WatchRequest, SitesServiceWatchServerStream) error {
	return func(ctx context.Context, _ *WatchRequest, stream SitesServiceWatchServerStream) error {
		entered <- struct{}{}

		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()

		for n := int32(1); ; n++ {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}

			if err := stream.Send(&WatchResponse{Sequence: n}); err != nil {
				return err
			}
		}
	}
}

func TestAStreamOpenAtShutdownEndsWithUnavailable(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{}, 1)
	spec := plain()
	spec.Config.ShutdownTimeout = 5 * time.Second

	r := serve(t, spec, []grpcserver.Service{&sites{watch: sendForever(entered)}})

	stream, err := watch(t.Context(), h2c(t, r))
	require.NoError(t, err)

	waitFor(t, entered)

	ended := make(chan error, 1)

	go func() {
		_, recvErr := receiveAll(stream)

		ended <- recvErr
	}()

	require.NoError(t, r.shutdown(t), "the server finishes shutting down without a shutdown timeout")

	code, message := codeOf(t, waitFor(t, ended))
	assert.Equal(t, codes.Unavailable, code)
	assert.Equal(t, drainedMessage, message)
}

func TestABidiHandlerWaitingToReceiveStopsAtShutdown(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{}, 1)
	returned := make(chan error, 1)
	spec := plain()
	spec.Config.ShutdownTimeout = 5 * time.Second

	r := serve(
		t,
		spec,
		[]grpcserver.Service{&sites{sync: func(_ context.Context, stream SitesServiceSyncServerStream) error {
			entered <- struct{}{}

			_, err := stream.Receive()

			returned <- err

			return err
		}}},
	)

	stream, err := h2c(t, r).NewStream(t.Context(), bidi, SitesServiceSyncProcedure)
	require.NoError(t, err)

	waitFor(t, entered)

	ended := make(chan error, 1)

	go func() {
		var res SyncResponse

		ended <- stream.RecvMsg(&res)
	}()

	require.NoError(t, r.shutdown(t), "the server finishes shutting down without a shutdown timeout")
	require.Error(t, waitFor(t, returned), "the handler stopped waiting")

	code, message := codeOf(t, waitFor(t, ended))
	assert.Equal(t, codes.Unavailable, code)
	assert.Equal(t, drainedMessage, message)
}

func TestAStreamBlockedPastItsDeadlineDoesntHoldTheShutdown(t *testing.T) {
	t.Parallel()

	for name, block := range blockers {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			entered, returned := make(chan context.Context, 1), make(chan error, 1)
			spec := plain()
			spec.Config.ShutdownTimeout = 3 * time.Second

			r := serve(t, spec, []grpcserver.Service{syncing(block, entered, returned)})

			vanish(t, r, "300m")
			waitFor(t, waitFor(t, entered).Done())

			require.NoError(t, r.shutdown(t), "the server finishes shutting down without a shutdown timeout")
			require.Error(t, waitFor(t, returned), "the handler stopped waiting")
		})
	}
}

func TestAUnaryCallInFlightFinishesAtShutdown(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{}, 1)
	spec := plain()
	spec.Config.ShutdownTimeout = 5 * time.Second

	r := serve(
		t,
		spec,
		[]grpcserver.Service{&sites{get: func(_ context.Context, req *GetRequest) (*GetResponse, error) {
			entered <- struct{}{}

			time.Sleep(200 * time.Millisecond)

			return &GetResponse{Name: req.GetName()}, nil
		}}},
	)

	type result struct {
		res *GetResponse
		err error
	}

	results := make(chan result, 1)
	conn := h2c(t, r)

	go func() {
		res, err := get(t.Context(), conn, "acme")

		results <- result{res, err}
	}()

	waitFor(t, entered)
	time.Sleep(50 * time.Millisecond)

	require.NoError(t, r.shutdown(t))

	got := waitFor(t, results)
	require.NoError(t, got.err)
	assert.Equal(t, "acme", got.res.GetName())
}

func TestShutdownAsAStreamEnds(t *testing.T) {
	t.Parallel()

	for range 20 {
		release := make(chan struct{})
		entered := make(chan struct{}, 1)
		spec := plain()
		spec.Config.ShutdownTimeout = 5 * time.Second

		r := serve(t, spec, []grpcserver.Service{&sites{
			watch: func(_ context.Context, _ *WatchRequest, stream SitesServiceWatchServerStream) error {
				entered <- struct{}{}

				<-release

				return stream.Send(&WatchResponse{Sequence: 1})
			},
		}})

		stream, err := watch(t.Context(), h2c(t, r))
		require.NoError(t, err)

		waitFor(t, entered)

		close(release)
		r.stop()

		_, err = receiveAll(stream)
		if err != nil {
			code, _ := codeOf(t, err)
			assert.Equal(t, codes.Unavailable, code, "a stream ends cleanly or drained")
		}

		require.NoError(t, r.wait(t), "a late stop does nothing")
	}
}

// failWith is a SitesService whose Get returns err, or panics when err is nil.
func failWith(err error) *sites {
	return &sites{get: func(_ context.Context, req *GetRequest) (*GetResponse, error) {
		switch {
		case req.GetName() == "ok":
			return &GetResponse{Name: "ok"}, nil
		case err == nil:
			panic("the handler broke")
		default:
			return nil, err
		}
	}}
}

// downstreamNotFound returns the error a downstream Connect call fails with when its server answers NotFound naming
// an internal address.
func downstreamNotFound(t *testing.T) error {
	t.Helper()

	server := connect.NewServer()
	RegisterUsersServiceHandler(server, notFoundUsers{})

	mux := http.NewServeMux()
	connecthttp.Mount(mux, server)

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := NewUsersServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL)))

	_, err := client.Lookup(t.Context(), &LookupRequest{Name: "ada"})
	require.Error(t, err)

	return err
}

// notFoundUsers is a UsersService whose Lookup fails with NotFound, naming an internal address.
type notFoundUsers struct {
	UnimplementedUsersServiceHandler
}

func (notFoundUsers) Lookup(context.Context, *LookupRequest) (*LookupResponse, error) {
	return nil, connect.NewError(connect.CodeNotFound, "no user at 10.0.0.5")
}

func TestInternalErrorsStayOffTheWire(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		err     error
		code    codes.Code
		message string
	}{
		{name: "plain error", err: errors.New("pq: connection refused to 10.0.0.5"), code: codes.Unknown},
		{
			name: "context error with detail",
			err:  fmt.Errorf("querying 10.0.0.5: %w", context.DeadlineExceeded),
			code: codes.DeadlineExceeded,
		},
		{name: "downstream call's error", err: downstreamNotFound(t), code: codes.Internal},
		{
			name:    "coded error",
			err:     connect.NewError(connect.CodeNotFound, "site not found"),
			code:    codes.NotFound,
			message: "site not found",
		},
		{name: "panic", code: codes.Internal, message: "internal error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := serve(t, plain(), []grpcserver.Service{failWith(tt.err)})
			conn := h2c(t, r)

			_, err := get(t.Context(), conn, "fail")

			code, message := codeOf(t, err)
			assert.Equal(t, tt.code, code)
			assert.Equal(t, tt.message, message)
			assert.NotContains(t, message, "10.0.0.5")

			res, err := get(t.Context(), conn, "ok")
			require.NoError(t, err, "the server keeps serving")
			assert.Equal(t, "ok", res.GetName())
		})
	}
}

func TestFailuresTheClientCantSeeAreLogged(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		err   error
		stack bool
	}{
		{name: "plain error", err: errors.New("pq: connection refused to 10.0.0.5")},
		{name: "downstream call's error", err: downstreamNotFound(t)},
		{name: "panic", stack: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := newRecorder()
			r := serveWith(t, params{server: httpserver.ProviderParams{Logger: slog.New(rec)}}, plain(),
				[]grpcserver.Service{failWith(tt.err)}, grpcserver.WithName("grpc"))

			_, err := get(t.Context(), h2c(t, r), "fail")
			require.Error(t, err)

			logged := rec.atError()
			require.Len(t, logged, 1)
			assert.Equal(t, "acme.v1.SitesService/Get", logged[0].Attrs["procedure"])
			assert.Equal(t, "grpc", logged[0].Attrs["server"])

			if tt.stack {
				assert.Equal(t, "grpc handler panicked", logged[0].Message)
				assert.Equal(t, "the handler broke", logged[0].Attrs["panic"])
				assert.Contains(t, logged[0].Attrs["stack"], "grpcserver_test.failWith")
			} else {
				assert.Equal(t, "grpc call failed", logged[0].Message)
				assert.Equal(t, tt.err.Error(), logged[0].Attrs["error"])
			}
		})
	}
}

func TestACodedErrorIsntLogged(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	r := serveWith(t, params{server: httpserver.ProviderParams{Logger: slog.New(rec)}}, plain(),
		[]grpcserver.Service{failWith(connect.NewError(connect.CodeNotFound, "site not found"))})

	_, err := get(t.Context(), h2c(t, r), "fail")
	require.Error(t, err)

	assert.Empty(t, rec.atError())
}

func TestACancelledCallIsntLogged(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	entered := make(chan struct{}, 1)
	returned := make(chan struct{})

	r := serveWith(t, params{server: httpserver.ProviderParams{Logger: slog.New(rec)}}, plain(),
		[]grpcserver.Service{&sites{get: func(ctx context.Context, _ *GetRequest) (*GetResponse, error) {
			defer close(returned)

			entered <- struct{}{}

			<-ctx.Done()

			return nil, ctx.Err()
		}}})

	ctx, cancel := context.WithCancel(t.Context())
	failed := make(chan error, 1)
	conn := h2c(t, r)

	go func() {
		_, err := get(ctx, conn, "acme")

		failed <- err
	}()

	waitFor(t, entered)
	cancel()

	code, _ := codeOf(t, waitFor(t, failed))
	assert.Equal(t, codes.Canceled, code)

	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the handler never returned")
	}

	require.NoError(t, r.shutdown(t), "every record the call logs is written once Serve returns")
	assert.Empty(t, rec.atError())
}

func TestADrainedStreamIsntLogged(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	entered := make(chan struct{}, 1)
	spec := plain()
	spec.Config.ShutdownTimeout = 5 * time.Second

	r := serveWith(t, params{server: httpserver.ProviderParams{Logger: slog.New(rec)}}, spec,
		[]grpcserver.Service{&sites{watch: sendForever(entered)}})

	stream, err := watch(t.Context(), h2c(t, r))
	require.NoError(t, err)

	waitFor(t, entered)

	ended := make(chan error, 1)

	go func() {
		_, recvErr := receiveAll(stream)

		ended <- recvErr
	}()

	require.NoError(t, r.shutdown(t))

	code, _ := codeOf(t, waitFor(t, ended))
	assert.Equal(t, codes.Unavailable, code)
	assert.Empty(t, rec.atError())
}

func TestAQuerysOwnTimeoutIsLogged(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	r := serveWith(t, params{server: httpserver.ProviderParams{Logger: slog.New(rec)}}, plain(),
		[]grpcserver.Service{&sites{get: func(ctx context.Context, _ *GetRequest) (*GetResponse, error) {
			query, cancel := context.WithTimeout(ctx, time.Millisecond)
			defer cancel()

			<-query.Done()

			return nil, query.Err()
		}}})

	_, err := get(t.Context(), h2c(t, r), "acme")

	code, _ := codeOf(t, err)
	assert.Equal(t, codes.DeadlineExceeded, code)

	logged := rec.atError()
	require.Len(t, logged, 1)
	assert.Equal(t, "acme.v1.SitesService/Get", logged[0].Attrs["procedure"])
	assert.Equal(t, "DEADLINE_EXCEEDED", logged[0].Attrs["code"])
}

// bidi is the stream description of a bidi call through grpc-go.
var bidi = &grpc.StreamDesc{ServerStreams: true, ClientStreams: true}

// telemetry records the spans and metrics a server's requests produce.
type telemetry struct {
	spans  *tracetest.SpanRecorder
	reader *sdkmetric.ManualReader
	params httpserver.ProviderParams
}

func newTelemetry(t *testing.T) telemetry {
	t.Helper()

	spans := tracetest.NewSpanRecorder()
	reader := sdkmetric.NewManualReader()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	t.Cleanup(func() {
		_ = tp.Shutdown(t.Context())
		_ = mp.Shutdown(t.Context())
	})

	return telemetry{
		spans:  spans,
		reader: reader,
		params: httpserver.ProviderParams{TracerProvider: tp, MeterProvider: mp},
	}
}

// span waits for the request's server span to end and returns it, failing the test unless exactly one span ended.
func (tm telemetry) span(t *testing.T) sdktrace.ReadOnlySpan {
	t.Helper()

	require.Eventually(t, func() bool { return len(tm.spans.Ended()) > 0 }, 5*time.Second, time.Millisecond)

	spans := tm.spans.Ended()
	require.Len(t, spans, 1, "no second span is started")
	assert.Equal(t, trace.SpanKindServer, spans[0].SpanKind())

	return spans[0]
}

// methods returns the rpc.method of every http.server.request.duration data point recorded so far.
func (tm telemetry) methods(t *testing.T) []string {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, tm.reader.Collect(t.Context(), &rm))

	var methods []string

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "http.server.request.duration" {
				continue
			}

			hist, isHistogram := m.Data.(metricdata.Histogram[float64])
			require.True(t, isHistogram)

			for _, dp := range hist.DataPoints {
				method, _ := dp.Attributes.Value(semconv.RPCMethodKey)
				methods = append(methods, method.AsString())
			}
		}
	}

	return methods
}

// attrs returns span's attributes by key, each value as a string.
func attrs(span sdktrace.ReadOnlySpan) map[string]string {
	got := make(map[string]string)

	for _, a := range span.Attributes() {
		got[string(a.Key)] = a.Value.String()
	}

	return got
}

func TestTheRequestSpanIsNamedAfterTheProcedure(t *testing.T) {
	t.Parallel()

	tm := newTelemetry(t)
	r := serveWith(t, params{server: tm.params}, plain(), []grpcserver.Service{&sites{}})

	_, err := get(t.Context(), h2c(t, r), "acme")
	require.NoError(t, err)

	span := tm.span(t)
	got := attrs(span)

	assert.Equal(t, "acme.v1.SitesService/Get", span.Name(), "otelhttp's rename from the request's Pattern doesn't win")
	assert.Equal(t, "grpc", got["rpc.system.name"])
	assert.Equal(t, "acme.v1.SitesService/Get", got["rpc.method"])
	assert.Equal(t, "OK", got["rpc.response.status_code"])
	assert.NotContains(t, got, "rpc.method_original")
	assert.Equal(t, otelcodes.Unset, span.Status().Code)
	assert.Equal(t, []string{"acme.v1.SitesService/Get"}, tm.methods(t), "the metrics split by procedure")
}

func TestAConnectCallRecordsConnectRPC(t *testing.T) {
	t.Parallel()

	tm := newTelemetry(t)
	r := serveWith(t, params{server: tm.params}, plain(), []grpcserver.Service{&sites{}})

	_, err := connectClient(r).Get(t.Context(), &GetRequest{Name: "acme"})
	require.NoError(t, err)

	assert.Equal(t, "connectrpc", attrs(tm.span(t))["rpc.system.name"])
}

func TestTheSpanRecordsTheCodeTheClientGets(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		err    error
		client codes.Code
		code   string
		fault  bool
	}{
		{
			name:   "client fault",
			err:    connect.NewError(connect.CodeNotFound, "site not found"),
			client: codes.NotFound,
			code:   "NOT_FOUND",
		},
		{name: "panic", client: codes.Internal, code: "INTERNAL", fault: true},
		{
			name:   "plain error",
			err:    errors.New("pq: connection refused to 10.0.0.5"),
			client: codes.Unknown,
			code:   "UNKNOWN",
			fault:  true,
		},
		{
			name:   "downstream call's error",
			err:    downstreamNotFound(t),
			client: codes.Internal,
			code:   "INTERNAL",
			fault:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tm := newTelemetry(t)
			r := serveWith(t, params{server: tm.params}, plain(), []grpcserver.Service{failWith(tt.err)})

			_, err := get(t.Context(), h2c(t, r), "fail")
			code, _ := codeOf(t, err)

			span := tm.span(t)

			assert.Equal(t, tt.client, code)
			assert.Equal(t, tt.code, attrs(span)["rpc.response.status_code"], "the code the client got")

			if tt.fault {
				assert.Equal(t, otelcodes.Error, span.Status().Code)
			} else {
				assert.NotEqual(t, otelcodes.Error, span.Status().Code)
			}
		})
	}
}

func TestACappedCallRecordsDeadlineExceeded(t *testing.T) {
	t.Parallel()

	tm := newTelemetry(t)
	spec := plain()
	spec.MaxCallDuration = 100 * time.Millisecond

	r := serveWith(t, params{server: tm.params}, spec, []grpcserver.Service{waitForContext(make(chan error, 1))})

	_, err := get(t.Context(), h2c(t, r), "acme")

	code, _ := codeOf(t, err)
	assert.Equal(t, codes.DeadlineExceeded, code)

	span := tm.span(t)
	assert.Equal(t, "DEADLINE_EXCEEDED", attrs(span)["rpc.response.status_code"])
	assert.Equal(t, otelcodes.Error, span.Status().Code)
}

func TestACancelledCallRecordsCancelled(t *testing.T) {
	t.Parallel()

	tm := newTelemetry(t)
	entered := make(chan struct{}, 1)

	r := serveWith(t, params{server: tm.params}, plain(),
		[]grpcserver.Service{&sites{get: func(ctx context.Context, _ *GetRequest) (*GetResponse, error) {
			entered <- struct{}{}

			<-ctx.Done()

			return nil, ctx.Err()
		}}})

	ctx, cancel := context.WithCancel(t.Context())
	failed := make(chan error, 1)
	conn := h2c(t, r)

	go func() {
		_, err := get(ctx, conn, "acme")

		failed <- err
	}()

	waitFor(t, entered)
	cancel()
	waitFor(t, failed)

	assert.Equal(t, "CANCELLED", attrs(tm.span(t))["rpc.response.status_code"])
}

func TestAMessageTooLargeIsStillNamed(t *testing.T) {
	t.Parallel()

	tm := newTelemetry(t)
	spec := plain()
	spec.MaxMessageSize = 1024

	r := serveWith(t, params{server: tm.params}, spec, []grpcserver.Service{&sites{}})

	var res GetResponse

	err := h2c(t, r).Invoke(t.Context(), SitesServiceGetProcedure, &GetRequest{Padding: make([]byte, 2048)}, &res)
	require.Error(t, err)

	span := tm.span(t)
	assert.Equal(t, "acme.v1.SitesService/Get", span.Name())
	assert.Equal(t, "RESOURCE_EXHAUSTED", attrs(span)["rpc.response.status_code"])
}

// schemaless registers /acme.v1.HandService/Echo, a unary method built by hand with no schema in its Spec, which
// answers with the name it's sent.
var schemaless = grpcserver.RegisterFunc(func(s *connect.Server) {
	s.Register(connect.Method{
		Spec: connect.Spec{StreamType: connect.StreamTypeUnary, Procedure: "/acme.v1.HandService/Echo"},
		Handler: func(_ context.Context, _ connect.Spec, stream connect.ServerStream) error {
			var req GetRequest

			if err := stream.Receive(&req); err != nil {
				return err
			}

			return stream.Send(&GetResponse{Name: req.GetName()})
		},
	})
})

func TestAMethodRegisteredWithoutASchemaIsNamed(t *testing.T) {
	t.Parallel()

	tm := newTelemetry(t)
	r := serveWith(t, params{server: tm.params}, plain(), []grpcserver.Service{schemaless})

	var res GetResponse

	require.NoError(t, h2c(t, r).Invoke(t.Context(), "/acme.v1.HandService/Echo", &GetRequest{Name: "acme"}, &res))
	assert.Equal(t, "acme", res.GetName())

	span := tm.span(t)
	got := attrs(span)

	assert.Equal(t, "acme.v1.HandService/Echo", span.Name())
	assert.Equal(t, "acme.v1.HandService/Echo", got["rpc.method"])
	assert.NotContains(t, got, "rpc.method_original")
	assert.Equal(t, []string{"acme.v1.HandService/Echo"}, tm.methods(t))
}

func TestAMadeUpMethodIsRecordedAsOther(t *testing.T) {
	t.Parallel()

	tm := newTelemetry(t)
	r := serveWith(t, params{server: tm.params}, plain(), []grpcserver.Service{&sites{}})

	var res GetResponse

	err := h2c(t, r).Invoke(t.Context(), "/acme.v1.SitesService/Whatever123", &GetRequest{}, &res)

	code, _ := codeOf(t, err)
	assert.Equal(t, codes.Unimplemented, code)

	span := tm.span(t)
	got := attrs(span)

	assert.Equal(t, "_OTHER", span.Name())
	assert.Equal(t, "_OTHER", got["rpc.method"])
	assert.Equal(t, "acme.v1.SitesService/Whatever123", got["rpc.method_original"])
	assert.Equal(t, "UNIMPLEMENTED", got["rpc.response.status_code"])
	assert.Equal(t, []string{"_OTHER"}, tm.methods(t), "the metrics carry _OTHER, not the name sent")
}

// informed serves services on spec, with p's params, behind middleware that puts an Info on each request, and returns
// the server and a channel that receives each Info once its request has been handled.
func informed(
	t *testing.T,
	p params,
	spec grpcserver.Spec,
	services []grpcserver.Service,
	opts ...grpcserver.Option,
) (*running, <-chan *requestinfo.Info) {
	t.Helper()

	infos := make(chan *requestinfo.Info, 1)

	p.middleware = append(p.middleware, httpserver.MiddlewareFunc(
		func(w http.ResponseWriter, r *http.Request, next http.Handler) {
			info := new(requestinfo.Info)

			defer func() { infos <- info }()

			next.ServeHTTP(w, r.WithContext(requestinfo.NewContext(r.Context(), info)))
		},
	))

	return serveWith(t, p, spec, services, opts...), infos
}

func TestACallsOutcomeReachesTheRequestsInfo(t *testing.T) {
	t.Parallel()

	refuse := grpcserver.InterceptorFunc(func(connect.ServerFunc) connect.ServerFunc {
		return func(context.Context, connect.Spec, connect.ServerStream) error {
			return connect.NewError(connect.CodeUnauthenticated, "no token")
		}
	})

	tests := []struct {
		name      string
		service   *sites
		opts      []grpcserver.Option
		procedure string
		want      requestinfo.RPC
	}{
		{
			name:      "a success",
			service:   &sites{},
			procedure: SitesServiceGetProcedure,
			want:      requestinfo.RPC{Procedure: "acme.v1.SitesService/Get", Code: "OK", Status: http.StatusOK},
		},
		{
			name:      "a failure",
			service:   failWith(connect.NewError(connect.CodeNotFound, "site not found")),
			procedure: SitesServiceGetProcedure,
			want: requestinfo.RPC{
				Procedure: "acme.v1.SitesService/Get",
				Code:      "NOT_FOUND",
				Status:    http.StatusNotFound,
			},
		},
		{
			name:      "a panic",
			service:   failWith(nil),
			procedure: SitesServiceGetProcedure,
			want: requestinfo.RPC{
				Procedure: "acme.v1.SitesService/Get", Code: "INTERNAL", Status: http.StatusInternalServerError,
			},
		},
		{
			name:      "a refusal by an app's interceptor",
			service:   &sites{},
			opts:      []grpcserver.Option{grpcserver.WithInterceptors(refuse)},
			procedure: SitesServiceGetProcedure,
			want: requestinfo.RPC{
				Procedure: "acme.v1.SitesService/Get", Code: "UNAUTHENTICATED", Status: http.StatusUnauthorized,
			},
		},
		{
			name:      "a made-up method",
			service:   &sites{},
			procedure: "/acme.v1.SitesService/Whatever123",
			want:      requestinfo.RPC{Procedure: "_OTHER", Code: "UNIMPLEMENTED", Status: http.StatusNotImplemented},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			for name, p := range map[string]params{"no telemetry": {}, "traced": {server: newTelemetry(t).params}} {
				r, infos := informed(t, p, plain(), []grpcserver.Service{tt.service}, tt.opts...)

				var res GetResponse

				// The Info says how it ended.
				_ = h2c(t, r).Invoke(t.Context(), tt.procedure, &GetRequest{Name: "acme"}, &res)

				rpc, called := waitFor(t, infos).RPC()
				assert.True(t, called, name)
				assert.Equal(t, tt.want, rpc, name)
			}
		})
	}
}

func TestADrainedStreamReachesTheRequestsInfo(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{}, 1)
	spec := plain()
	spec.Config.ShutdownTimeout = 5 * time.Second

	r, infos := informed(t, params{}, spec, []grpcserver.Service{&sites{watch: sendForever(entered)}})

	stream, err := watch(t.Context(), h2c(t, r))
	require.NoError(t, err)

	waitFor(t, entered)

	go func() { _, _ = receiveAll(stream) }()

	require.NoError(t, r.shutdown(t))

	rpc, _ := waitFor(t, infos).RPC()
	assert.Equal(t, requestinfo.RPC{
		Procedure: "acme.v1.SitesService/Watch", Code: "UNAVAILABLE", Status: http.StatusServiceUnavailable,
	}, rpc)
}

// connect-go doesn't export the HTTP status it answers each code with, so this is what fails when it changes one.
func TestTheReportedStatusIsTheOneConnectAnswersWith(t *testing.T) {
	t.Parallel()

	for code := connect.CodeCanceled; code <= connect.CodeUnauthenticated; code++ {
		t.Run(code.String(), func(t *testing.T) {
			t.Parallel()

			r, infos := informed(t, params{}, plain(), []grpcserver.Service{failWith(connect.NewError(code, "failed"))})

			req, err := http.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"http://"+r.addr()+SitesServiceGetProcedure,
				strings.NewReader("{}"),
			)
			require.NoError(t, err)

			req.Header.Set("Content-Type", "application/json")

			res, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			require.NoError(t, res.Body.Close())

			rpc, _ := waitFor(t, infos).RPC()
			assert.Equal(t, res.StatusCode, rpc.Status)
		})
	}
}

// failingRead registers /acme.v1.HandService/Read, a unary method without side effects, so one a Connect client may call
// with a GET, which fails with err.
func failingRead(err error) grpcserver.Service {
	return grpcserver.RegisterFunc(func(s *connect.Server) {
		s.Register(connect.Method{
			Spec: connect.Spec{
				StreamType:       connect.StreamTypeUnary,
				Procedure:        "/acme.v1.HandService/Read",
				IdempotencyLevel: connect.IdempotencyNoSideEffects,
			},
			Handler: func(context.Context, connect.Spec, connect.ServerStream) error { return err },
		})
	})
}

func TestANotModifiedAnswerIsntAFailure(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		method string
		query  string
		body   string
		err    error
		code   string
		status int
		fault  bool
	}{
		{
			name:   "a GET",
			method: http.MethodGet,
			query:  "?connect=v1&encoding=json&message=%7B%7D",
			err:    connecthttp.NewNotModifiedError(),
			code:   "OK",
			status: http.StatusNotModified,
		},
		{
			name:   "a GET passing on a downstream call's",
			method: http.MethodGet,
			query:  "?connect=v1&encoding=json&message=%7B%7D",
			err:    connecthttp.NewNotModifiedError().WithRemote(),
			code:   "OK",
			status: http.StatusNotModified,
		},
		{
			name:   "a POST, which connect answers with an error",
			method: http.MethodPost,
			body:   "{}",
			err:    connecthttp.NewNotModifiedError(),
			code:   "UNKNOWN",
			status: http.StatusInternalServerError,
			fault:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tm := newTelemetry(t)
			rec := newRecorder()
			p := params{server: tm.params}
			p.server.Logger = slog.New(rec)

			r, infos := informed(t, p, plain(), []grpcserver.Service{failingRead(tt.err)})

			req, err := http.NewRequestWithContext(
				t.Context(),
				tt.method,
				"http://"+r.addr()+"/acme.v1.HandService/Read"+tt.query,
				strings.NewReader(tt.body),
			)
			require.NoError(t, err)

			req.Header.Set("Content-Type", "application/json")

			res, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			require.NoError(t, res.Body.Close())

			rpc, _ := waitFor(t, infos).RPC()
			span := tm.span(t)

			assert.Equal(t, tt.status, res.StatusCode)
			assert.Equal(t, requestinfo.RPC{
				Procedure: "acme.v1.HandService/Read", Code: tt.code, Status: tt.status,
			}, rpc)
			assert.Equal(t, tt.code, attrs(span)["rpc.response.status_code"])
			assert.Equal(t, tt.fault, span.Status().Code == otelcodes.Error)
			assert.Empty(t, rec.atError())
		})
	}
}

func TestACallConnectRefusesReachesTheRequestsInfoAsNone(t *testing.T) {
	t.Parallel()

	r, infos := informed(t, params{}, plain(), []grpcserver.Service{&sites{}})

	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)

	client := &http.Client{Transport: &http.Transport{Protocols: protocols}}
	t.Cleanup(client.CloseIdleConnections)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://"+r.addr()+SitesServiceGetProcedure,
		nil,
	)
	require.NoError(t, err)

	req.Header.Set("Content-Type", "application/grpc+proto")
	req.Header.Set("TE", "trailers")
	req.Header.Set("Grpc-Timeout", "0n")

	res, err := client.Do(req)
	require.NoError(t, err)

	_, err = io.Copy(io.Discard, res.Body)
	require.NoError(t, err)
	require.NoError(t, res.Body.Close())

	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.Equal(t, "4", cmp.Or(res.Trailer.Get("Grpc-Status"), res.Header.Get("Grpc-Status")), "DEADLINE_EXCEEDED")

	_, called := waitFor(t, infos).RPC()
	assert.False(t, called)
}

// A call that aborts never returns a code, so its procedure is reported on the way in.
func TestAnAbortedCallReachesTheRequestsInfoWithNoCode(t *testing.T) {
	t.Parallel()

	r, infos := informed(t, params{}, plain(), []grpcserver.Service{
		&sites{get: func(context.Context, *GetRequest) (*GetResponse, error) { panic(http.ErrAbortHandler) }},
	})

	_, err := get(t.Context(), h2c(t, r), "acme")
	require.Error(t, err)

	rpc, _ := waitFor(t, infos).RPC()
	assert.Equal(t, requestinfo.RPC{Procedure: "acme.v1.SitesService/Get"}, rpc)
}
