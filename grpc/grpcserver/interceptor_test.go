package grpcserver_test

import (
	"context"
	"slices"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/grpc/grpcserver"
)

var (
	_ grpcserver.Interceptor        = grpcserver.InterceptorFunc(nil)
	_ grpcserver.Interceptor        = step{}
	_ grpcserver.OrderedInterceptor = orderedStep{}
)

// trail records, in order, the names of the interceptors and handlers a call ran through.
type trail struct {
	mu    sync.Mutex
	names []string
}

func (tr *trail) add(name string) {
	tr.mu.Lock()
	defer tr.mu.Unlock()

	tr.names = append(tr.names, name)
}

func (tr *trail) all() []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()

	return slices.Clone(tr.names)
}

// step is an Interceptor that adds its name to the trail before passing the call on.
type step struct {
	name  string
	trail *trail
}

func (s step) Intercept(next connect.ServerFunc) connect.ServerFunc {
	return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
		s.trail.add(s.name)

		return next(ctx, spec, stream)
	}
}

// orderedStep is a step declaring its order.
type orderedStep struct {
	step

	order int
}

func (o orderedStep) Order() int {
	return o.order
}

// traced is a SitesService whose Get adds "handler" to tr.
func traced(tr *trail) *sites {
	return &sites{get: func(_ context.Context, req *GetRequest) (*GetResponse, error) {
		tr.add("handler")

		return &GetResponse{Name: req.GetName()}, nil
	}}
}

// callThrough serves one Get on a server built without fx with interceptors, and returns the trail it left.
func callThrough(t *testing.T, tr *trail, interceptors ...grpcserver.Interceptor) []string {
	t.Helper()

	r := serve(t, plain(), []grpcserver.Service{traced(tr)}, grpcserver.WithInterceptors(interceptors...))

	_, err := get(t.Context(), h2c(t, r), "acme")
	require.NoError(t, err)

	return tr.all()
}

func TestInterceptorsRunLowestOrderOutermost(t *testing.T) {
	t.Parallel()

	tr := &trail{}

	got := callThrough(t, tr,
		orderedStep{name: "auth", trail: tr, order: 10},
		step{name: "logging", trail: tr},
		orderedStep{name: "recovery", trail: tr, order: -10},
	)

	assert.Equal(t, []string{"recovery", "logging", "auth", "handler"}, got)
}

func TestEqualOrdersKeepTheirGivenOrder(t *testing.T) {
	t.Parallel()

	tr := &trail{}

	got := callThrough(t, tr, step{name: "a", trail: tr}, step{name: "b", trail: tr}, step{name: "c", trail: tr})

	assert.Equal(t, []string{"a", "b", "c", "handler"}, got)
}

func TestInterceptorsGivenMoreThanOnceAddUp(t *testing.T) {
	t.Parallel()

	tr := &trail{}
	r := serve(t, plain(), []grpcserver.Service{traced(tr)},
		grpcserver.WithInterceptors(step{name: "a", trail: tr}),
		grpcserver.WithInterceptors(step{name: "b", trail: tr}),
	)

	_, err := get(t.Context(), h2c(t, r), "acme")
	require.NoError(t, err)

	assert.Equal(t, []string{"a", "b", "handler"}, tr.all())
}

func TestOrderedReplacesTheOrder(t *testing.T) {
	t.Parallel()

	tr := &trail{}

	got := callThrough(t, tr,
		step{name: "logging", trail: tr},
		grpcserver.Ordered(-1, orderedStep{name: "auth", trail: tr, order: 10}),
	)

	assert.Equal(t, []string{"auth", "logging", "handler"}, got)
}

func TestOrderedUnwrapsItsOwnResult(t *testing.T) {
	t.Parallel()

	i := &step{name: "auth", trail: &trail{}}

	assert.Equal(t, grpcserver.Ordered(1, i), grpcserver.Ordered(1, grpcserver.Ordered(2, i)))
	assert.Equal(t, 1, grpcserver.Ordered(1, grpcserver.Ordered(2, i)).Order())
}

func TestAbsentInterceptorsAreLeftOut(t *testing.T) {
	t.Parallel()

	tr := &trail{}

	got := callThrough(t, tr,
		nil,
		(*step)(nil),
		grpcserver.InterceptorFunc(nil),
		grpcserver.Ordered(1, nil),
		grpcserver.Ordered(2, (*step)(nil)),
		step{name: "logging", trail: tr},
	)

	assert.Equal(t, []string{"logging", "handler"}, got)
}

func TestAConnectServerInterceptorConvertsToAnInterceptor(t *testing.T) {
	t.Parallel()

	tr := &trail{}

	var adapted connect.ServerInterceptor = func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			tr.add("adapted")

			return next(ctx, spec, stream)
		}
	}

	got := callThrough(t, tr, grpcserver.InterceptorFunc(adapted))

	assert.Equal(t, []string{"adapted", "handler"}, got)
}
