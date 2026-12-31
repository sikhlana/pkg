package grpcserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime/debug"
	"strings"
	"sync/atomic"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpserver/requestinfo"
)

// otherMethod stands for an unknown method in telemetry, so a client sending made-up names can't add metric series.
const otherMethod = "_OTHER"

// drainedMessage is the fixed message of the Unavailable a streaming call gets when its server shuts down.
const drainedMessage = "server shutting down"

// grpcNames are the codes by gRPC's names, which OpenTelemetry records whatever the protocol, since Connect's codes are
// gRPC's. connect's Code.String is lowercase and spells canceled with one l.
var grpcNames = map[connect.Code]string{
	0:                              "OK",
	connect.CodeCanceled:           "CANCELLED",
	connect.CodeUnknown:            "UNKNOWN",
	connect.CodeInvalidArgument:    "INVALID_ARGUMENT",
	connect.CodeDeadlineExceeded:   "DEADLINE_EXCEEDED",
	connect.CodeNotFound:           "NOT_FOUND",
	connect.CodeAlreadyExists:      "ALREADY_EXISTS",
	connect.CodePermissionDenied:   "PERMISSION_DENIED",
	connect.CodeResourceExhausted:  "RESOURCE_EXHAUSTED",
	connect.CodeFailedPrecondition: "FAILED_PRECONDITION",
	connect.CodeAborted:            "ABORTED",
	connect.CodeOutOfRange:         "OUT_OF_RANGE",
	connect.CodeUnimplemented:      "UNIMPLEMENTED",
	connect.CodeInternal:           "INTERNAL",
	connect.CodeUnavailable:        "UNAVAILABLE",
	connect.CodeDataLoss:           "DATA_LOSS",
	connect.CodeUnauthenticated:    "UNAUTHENTICATED",
}

// statusClientClosedRequest is the status Connect gives Canceled, one net/http has no name for.
const statusClientClosedRequest = 499

// httpStatuses are the codes' HTTP equivalents, as the Connect protocol defines them. connect-go answers a unary Connect
// call with them but doesn't export its own table.
var httpStatuses = map[connect.Code]int{
	0:                              http.StatusOK,
	connect.CodeCanceled:           statusClientClosedRequest,
	connect.CodeUnknown:            http.StatusInternalServerError,
	connect.CodeInvalidArgument:    http.StatusBadRequest,
	connect.CodeDeadlineExceeded:   http.StatusGatewayTimeout,
	connect.CodeNotFound:           http.StatusNotFound,
	connect.CodeAlreadyExists:      http.StatusConflict,
	connect.CodePermissionDenied:   http.StatusForbidden,
	connect.CodeResourceExhausted:  http.StatusTooManyRequests,
	connect.CodeFailedPrecondition: http.StatusBadRequest,
	connect.CodeAborted:            http.StatusConflict,
	connect.CodeOutOfRange:         http.StatusBadRequest,
	connect.CodeUnimplemented:      http.StatusNotImplemented,
	connect.CodeInternal:           http.StatusInternalServerError,
	connect.CodeUnavailable:        http.StatusServiceUnavailable,
	connect.CodeDataLoss:           http.StatusInternalServerError,
	connect.CodeUnauthenticated:    http.StatusUnauthorized,
}

// procedures is the set of procedures a server's services registered.
type procedures map[string]struct{}

// builtins returns the interceptors every server runs outside the ones it's given, outermost first. known is the
// server's registered procedures, filled before it serves.
func builtins(logger *slog.Logger, known procedures) []connect.ServerInterceptor {
	return []connect.ServerInterceptor{
		instrument(known),
		drain,
		logErrors(logger),
		recoverPanics(logger),
	}
}

// instrument returns the interceptor that names the span httpserver started for the request after the procedure,
// without its leading slash, and records on it the RPC system, the method and the code the client receives, marking
// it an error for the codes OpenTelemetry counts as server faults. A procedure not in known is recorded as _OTHER,
// keeping the name the client sent on the span alone. It adds the method to otelhttp's labeler, when the request
// carries one, so the server metrics split by procedure whether or not the span records. It starts no span.
//
// It also reports the call to the requestinfo.Info the request carries, if any, whether or not the span records: the
// method before the call runs, so one that aborts still has it, and the code and its HTTP equivalent once it returns.
//
// A call answered as not modified is recorded and reported as OK, with a 304.
func instrument(known procedures) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			procedure := strings.TrimPrefix(spec.Procedure, "/")
			method := procedure

			if _, ok := known[spec.Procedure]; !ok {
				method = otherMethod
			}

			if labeler, labeled := otelhttp.LabelerFromContext(ctx); labeled {
				labeler.Add(semconv.RPCMethod(method))
			}

			info, informed := requestinfo.FromContext(ctx)

			if informed {
				info.SetRPC(requestinfo.RPC{Procedure: method})
			}

			span := trace.SpanFromContext(ctx)

			if span.IsRecording() {
				nameCall(ctx, span, method, procedure)
			}

			err := next(ctx, spec, stream)
			code, status := outcome(ctx, err)

			if informed {
				info.SetRPC(requestinfo.RPC{Procedure: method, Code: grpcName(code), Status: status})
			}

			if span.IsRecording() {
				recordCode(span, code)
			}

			return err
		}
	}
}

// nameCall names span after method and records the RPC system and the method on it, with procedure, the name the client
// sent, when method is _OTHER.
func nameCall(ctx context.Context, span trace.Span, method, procedure string) {
	attrs := []attribute.KeyValue{rpcSystem(ctx), semconv.RPCMethod(method)}

	if method == otherMethod {
		attrs = append(attrs, semconv.RPCMethodOriginal(procedure))
	}

	span.SetName(method)
	span.SetAttributes(attrs...)
}

// recordCode records on span the code the client receives, marking it an error for a server fault.
func recordCode(span trace.Span, code connect.Code) {
	span.SetAttributes(semconv.RPCResponseStatusCode(grpcName(code)))

	if serverFault(code) {
		span.SetStatus(codes.Error, grpcName(code))
	}
}

// rpcSystem returns the rpc.system.name of the call's protocol: grpc for gRPC and gRPC-Web, connectrpc for Connect.
func rpcSystem(ctx context.Context) attribute.KeyValue {
	if info, ok := connect.CallInfoForServerContext(ctx); ok && info.Protocol == connect.ProtocolNameConnect {
		return semconv.RPCSystemNameConnectrpc
	}

	return semconv.RPCSystemNameGRPC
}

// drain ends a streaming call with Unavailable once its server shuts down, as httpserver.ShuttingDown signals, so the
// client reconnects elsewhere and the drain finishes within the shutdown timeout. It cancels the handler's context and
// stops the request, unblocking a handler waiting to receive or blocked sending to a client that stopped reading. It
// stops the request when the call's own context ends too, at the client's deadline or the cap, since neither wait
// watches the context, and leaves the handler's result as the call's. Unary calls are left to finish. The watcher it
// starts for a call ends before it returns. A stream whose handler returns at the moment the server shuts down may
// still be answered Unavailable rather than with the handler's own result, so the client retries it: streaming handlers
// stay idempotent.
func drain(next connect.ServerFunc) connect.ServerFunc {
	return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
		if spec.StreamType == connect.StreamTypeUnary {
			return next(ctx, spec, stream)
		}

		// Nil, so never ready, for a call no httpserver server serves.
		shuttingDown := httpserver.ShuttingDown(ctx)

		ctx, cancel := context.WithCancel(ctx)
		defer cancel()

		// running until the handler returns or the server shuts down, whichever comes first.
		const (
			running int32 = iota
			returned
			drained
		)

		var state atomic.Int32

		watched := make(chan struct{})

		go func() {
			defer close(watched)

			select {
			case <-shuttingDown:
				if !state.CompareAndSwap(running, drained) {
					return
				}

				cancel()
			case <-ctx.Done():
				// A handler that has returned still has its status to write, so its deadlines stay.
				if state.Load() != running {
					return
				}
			}

			stopperFrom(ctx).stop()
		}()

		err := next(ctx, spec, stream)
		finished := state.CompareAndSwap(running, returned)

		cancel()
		<-watched

		if !finished {
			return connect.NewError(connect.CodeUnavailable, drainedMessage)
		}

		return err
	}
}

// logErrors returns the interceptor that logs at Error every failure the client receives without a message of the
// handler's: an error that isn't a *connect.Error, and a remote one, a downstream call's. It doesn't log a
// *connect.Error the handler built, its deliberate answer, nor a context error once the call's own context has ended,
// which is the caller's choice or the server's limit, nor one answered as not modified, wherever it came from.
func logErrors(logger *slog.Logger) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			err := next(ctx, spec, stream)

			if err == nil || notModified(ctx, err) {
				return err
			}

			if cerr, ok := errors.AsType[*connect.Error](err); ok && cerr != nil && !cerr.IsRemote() {
				return err
			}

			if ctx.Err() != nil && isContextError(err) {
				return err
			}

			logger.LogAttrs(ctx, slog.LevelError, "grpc call failed",
				slog.String("procedure", strings.TrimPrefix(spec.Procedure, "/")),
				slog.String("code", grpcName(clientCode(ctx, err))),
				slog.String("error", err.Error()),
			)

			return err
		}
	}
}

// recoverPanics returns the interceptor that turns a panic into Internal with a fixed message, logging it at Error
// with its stack, so the server keeps serving. It re-panics http.ErrAbortHandler, which net/http uses to abort a
// response.
func recoverPanics(logger *slog.Logger) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) (err error) {
			defer func() {
				v := recover()

				switch v {
				case nil:
				case http.ErrAbortHandler:
					panic(v)
				default:
					logger.LogAttrs(ctx, slog.LevelError, "grpc handler panicked",
						slog.String("procedure", strings.TrimPrefix(spec.Procedure, "/")),
						slog.String("panic", fmt.Sprint(v)),
						slog.String("stack", string(debug.Stack())),
					)

					err = connect.NewError(connect.CodeInternal, "internal error")
				}
			}()

			return next(ctx, spec, stream)
		}
	}
}

// outcome returns what a call that returned err is recorded as: the code the client receives and its HTTP equivalent,
// or OK and 304 for one answered as not modified. That one's code is Unknown, but nothing failed.
func outcome(ctx context.Context, err error) (connect.Code, int) {
	if notModified(ctx, err) {
		return 0, http.StatusNotModified
	}

	code := clientCode(ctx, err)

	return code, httpStatus(code)
}

// notModified reports whether connecthttp answers err with a 304, as it does its not-modified error on a GET alone. A
// POST gets an Unknown.
func notModified(ctx context.Context, err error) bool {
	info, ok := connecthttp.ServerInfoForContext(ctx)

	return ok && info.HTTPMethod() == http.MethodGet && connecthttp.IsNotModifiedError(err)
}

// clientCode returns the code the client receives for a call that returned err, as connecthttp derives it once the
// call returns: OK for nil, a *connect.Error's own code, a remote one's as the call's context's when it's done and
// Internal otherwise, and for any other error Canceled or DeadlineExceeded when it's a context error, and Unknown
// when it isn't.
func clientCode(ctx context.Context, err error) connect.Code {
	if err == nil {
		return 0
	}

	cerr, ok := errors.AsType[*connect.Error](err)

	switch {
	case !ok || cerr == nil:
		return contextCode(err)
	case !cerr.IsRemote():
		return cerr.Code()
	case ctx.Err() != nil:
		return contextCode(ctx.Err())
	default:
		return connect.CodeInternal
	}
}

// contextCode returns Canceled or DeadlineExceeded for a context error, counting os.ErrDeadlineExceeded as
// DeadlineExceeded as connecthttp does, and Unknown for any other error.
func contextCode(err error) connect.Code {
	switch {
	case errors.Is(err, context.Canceled):
		return connect.CodeCanceled
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded):
		return connect.CodeDeadlineExceeded
	default:
		return connect.CodeUnknown
	}
}

// isContextError reports whether err is a context error as connecthttp counts them: context.Canceled,
// context.DeadlineExceeded or os.ErrDeadlineExceeded, which dial and i/o timeouts carry.
func isContextError(err error) bool {
	return contextCode(err) != connect.CodeUnknown
}

// grpcName returns code's name as gRPC spells it.
func grpcName(code connect.Code) string {
	if name, ok := grpcNames[code]; ok {
		return name
	}

	return grpcNames[connect.CodeUnknown]
}

// httpStatus returns code's HTTP equivalent.
func httpStatus(code connect.Code) int {
	if status, ok := httpStatuses[code]; ok {
		return status
	}

	return httpStatuses[connect.CodeUnknown]
}

// serverFault reports whether OpenTelemetry's gRPC conventions count code as the server's fault.
func serverFault(code connect.Code) bool {
	switch code { //nolint:exhaustive // Every other code is the client's fault or a success.
	case connect.CodeUnknown, connect.CodeDeadlineExceeded, connect.CodeUnimplemented, connect.CodeInternal,
		connect.CodeUnavailable, connect.CodeDataLoss:
		return true
	default:
		return false
	}
}
