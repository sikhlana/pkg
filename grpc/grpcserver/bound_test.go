package grpcserver_test

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"

	"go.saifmahmud.name/pkg/grpc/grpcserver"
	"go.saifmahmud.name/pkg/http/httpserver"
)

// waitForContext returns a SitesService whose Get waits for its context to end, sends the context's error to ended
// and returns it.
func waitForContext(ended chan<- error) *sites {
	return &sites{get: func(ctx context.Context, _ *GetRequest) (*GetResponse, error) {
		<-ctx.Done()

		ended <- ctx.Err()

		return nil, ctx.Err()
	}}
}

func TestAStreamOutlivesTheWriteTimeout(t *testing.T) {
	t.Parallel()

	spec := plain()
	spec.WriteTimeout = 200 * time.Millisecond

	r := serve(t, spec, []grpcserver.Service{&sites{
		watch: func(_ context.Context, _ *WatchRequest, stream SitesServiceWatchServerStream) error {
			ticker := time.NewTicker(100 * time.Millisecond)
			defer ticker.Stop()

			for n := range int32(6) {
				<-ticker.C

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
	assert.Equal(t, []int32{1, 2, 3, 4, 5, 6}, got)
}

func TestTheCapEndsACall(t *testing.T) {
	t.Parallel()

	const limit = 300 * time.Millisecond

	ended := make(chan error, 1)
	spec := plain()
	spec.MaxCallDuration = limit

	r := serve(t, spec, []grpcserver.Service{waitForContext(ended)})

	started := time.Now()
	_, err := get(t.Context(), h2c(t, r), "acme")
	elapsed := time.Since(started)

	code, _ := codeOf(t, err)
	assert.Equal(t, codes.DeadlineExceeded, code)
	assert.GreaterOrEqual(t, elapsed, limit)
	assert.Less(t, elapsed, limit+time.Second, "the context, not the HTTP deadline a second later, ended it")
	assert.ErrorIs(t, waitFor(t, ended), context.DeadlineExceeded, "the handler's context ended")
}

func TestTheClientsDeadlineComesFirst(t *testing.T) {
	t.Parallel()

	const deadline = 200 * time.Millisecond

	ended := make(chan error, 1)
	r := serve(t, plain(), []grpcserver.Service{waitForContext(ended)})

	ctx, cancel := context.WithTimeout(t.Context(), deadline)
	defer cancel()

	started := time.Now()
	_, err := get(ctx, h2c(t, r), "acme")
	elapsed := time.Since(started)

	code, _ := codeOf(t, err)
	assert.Equal(t, codes.DeadlineExceeded, code)
	assert.GreaterOrEqual(t, elapsed, deadline-10*time.Millisecond)
	assert.Less(t, elapsed, time.Second)
	// grpc-go also resets the stream at its deadline, so the handler's context may end cancelled instead.
	assert.Error(t, waitFor(t, ended), "the handler's context ended")
}

func TestTheCapEndsAStreamWaitingToReceive(t *testing.T) {
	t.Parallel()

	const limit = 300 * time.Millisecond

	rec := newRecorder()
	entered, returned := make(chan context.Context, 1), make(chan error, 1)
	spec := plain()
	spec.MaxCallDuration = limit

	r := serveWith(t, params{server: httpserver.ProviderParams{Logger: slog.New(rec)}}, spec,
		[]grpcserver.Service{syncing(blockers["receiving"], entered, returned)})

	started := time.Now()
	stream, err := h2c(t, r).NewStream(t.Context(), bidi, SitesServiceSyncProcedure)
	require.NoError(t, err)

	var res SyncResponse

	code, _ := codeOf(t, stream.RecvMsg(&res))
	elapsed := time.Since(started)

	assert.Equal(t, codes.DeadlineExceeded, code)
	assert.GreaterOrEqual(t, elapsed, limit)
	assert.Less(t, elapsed, limit+time.Second, "the cap, not the HTTP deadline a second later, ended it")
	require.ErrorIs(t, waitFor(t, returned), os.ErrDeadlineExceeded, "the handler stopped waiting")

	require.NoError(t, r.shutdown(t), "every record the call logs is written once Serve returns")
	assert.Empty(t, rec.atError())
}

func TestTheClientsDeadlineFreesABlockedHandler(t *testing.T) {
	t.Parallel()

	const deadline = 300 * time.Millisecond

	for name, block := range blockers {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			entered, returned := make(chan context.Context, 1), make(chan error, 1)
			r := serve(t, plain(), []grpcserver.Service{syncing(block, entered, returned)})

			started := time.Now()

			vanish(t, r, "300m")
			require.Error(t, waitFor(t, returned), "the handler stopped waiting")

			elapsed := time.Since(started)

			assert.GreaterOrEqual(t, elapsed, deadline-10*time.Millisecond)
			assert.Less(t, elapsed, deadline+2*time.Second, "freed within a second, not at the 5m cap")
		})
	}
}

func TestTheDefaultCapBoundsEveryCall(t *testing.T) {
	t.Parallel()

	r := serve(
		t,
		plain(),
		[]grpcserver.Service{&sites{get: func(ctx context.Context, _ *GetRequest) (*GetResponse, error) {
			deadline, ok := ctx.Deadline()

			if !ok {
				return &GetResponse{Name: "none"}, nil
			}

			return &GetResponse{Name: time.Until(deadline).Round(time.Minute).String()}, nil
		}}},
	)

	res, err := get(t.Context(), h2c(t, r), "acme")
	require.NoError(t, err)
	assert.Equal(t, grpcserver.DefaultMaxCallDuration.String(), res.GetName())
}

// hidingWriter is middleware that hands the rest of the chain a response writer without Unwrap, so
// http.ResponseController can't reach the connection's deadlines.
type hidingWriter struct{}

func (hidingWriter) ServeHTTP(w http.ResponseWriter, r *http.Request, next http.Handler) {
	next.ServeHTTP(struct{ http.ResponseWriter }{w}, r)
}

func TestDeadlinesThatCantBeSetAreLoggedOnce(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	logger := slog.New(rec)
	spec := plain()

	h, err := grpcserver.NewProvider(grpcserver.ProviderParams{Logger: logger})(
		spec, []grpcserver.Service{&sites{}}, grpcserver.WithName("grpc"),
	)
	require.NoError(t, err)

	s, err := httpserver.NewProvider(httpserver.ProviderParams{Logger: logger})(
		httpSpec(spec, httpserver.Chain(h, hidingWriter{})),
	)
	require.NoError(t, err)
	require.NoError(t, s.Listen(t.Context()))

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- s.Serve(ctx) }()

	t.Cleanup(func() {
		cancel()
		<-done
	})

	conn := h2c(t, &running{server: s})

	for range 2 {
		_, callErr := get(t.Context(), conn, "acme")
		require.NoError(t, callErr, "the call carries on under the server's timeouts")
	}

	var warnings []record

	for _, r := range rec.all() {
		if r.Level == slog.LevelWarn {
			warnings = append(warnings, r)
		}
	}

	require.Len(t, warnings, 1)
	assert.Equal(t, "grpc", warnings[0].Attrs["server"])
	assert.Contains(t, warnings[0].Attrs["error"], http.ErrNotSupported.Error())
}
