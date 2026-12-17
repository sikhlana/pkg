package httpbroadcast_test

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpbroadcast"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// peer is a stand-in replica answering each post with the next status from its script, then with the last one.
type peer struct {
	mu      sync.Mutex
	script  []int
	posts   int
	auth    []string
	release chan struct{}
}

// handler counts each post as it arrives and records its Authorization header, then, after waiting for release when
// it's set, answers from the script.
func (p *peer) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.posts++
		p.auth = append(p.auth, r.Header.Get("Authorization"))
		code := p.script[min(p.posts, len(p.script))-1]
		p.mu.Unlock()

		if p.release != nil {
			<-p.release
		}

		w.WriteHeader(code)
	})
}

// count returns how many posts the peer received.
func (p *peer) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.posts
}

// cluster is a sender with its resolver and network, and the peers it can reach.
type cluster struct {
	res    *resolver
	net    *network
	reader *sdkmetric.ManualReader
	logs   *logRecorder
	pub    broadcast.Publisher
}

// newCluster starts a peer server per host, routes each host to it, and opens a sender whose resolver answers with
// every host, configured by cfg, with fastRetries and unbounded clients.
func newCluster(t *testing.T, cfg httpbroadcast.PublishConfig, peers map[string]*peer) *cluster {
	t.Helper()

	return newClusterWith(t, cfg, fastRetries(), 0, peers)
}

// newClusterWith is newCluster with the sender's Settings s, and its clients' exchanges bounded by timeout, unbounded
// when it's zero.
func newClusterWith(
	t *testing.T,
	cfg httpbroadcast.PublishConfig,
	s httpbroadcast.Settings,
	timeout time.Duration,
	peers map[string]*peer,
) *cluster {
	t.Helper()

	c := &cluster{res: &resolver{}, net: newNetwork(), reader: sdkmetric.NewManualReader(), logs: &logRecorder{}}
	c.net.timeout = timeout
	hosts := make([]string, 0, len(peers))

	for host, p := range peers {
		srv := httptest.NewServer(p.handler())

		t.Cleanup(func() {
			if p.release != nil {
				close(p.release)
			}

			srv.Close()
		})

		addr, err := net.ResolveTCPAddr("tcp", srv.Listener.Addr().String())
		require.NoError(t, err)

		c.net.route(host, addr)
		hosts = append(hosts, host)
	}

	c.res.set(hosts...)

	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(c.reader))
	backend, err := httpbroadcast.New(s, httpbroadcast.Params{
		Config:         httpbroadcast.Config{Publish: cfg, Subscribe: subscribeOn("key")},
		ServerProvider: servers(),
		ClientProvider: c.net.clients(),
		Resolver:       c.res,
		Logger:         slog.New(c.logs),
		MeterProvider:  mp,
	})
	require.NoError(t, err)

	pub, err := backend.OpenPublisher(t.Context())
	require.NoError(t, err)

	c.pub = pub

	return c
}

// failuresByType returns the peer failures counted so far, by error.type.
func (c *cluster) failuresByType(t *testing.T) map[string]int64 {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, c.reader.Collect(t.Context(), &rm))

	types := map[string]int64{}

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			sum, ok := m.Data.(metricdata.Sum[int64])

			if !ok || m.Name != "broadcast.http.peer.failures" {
				continue
			}

			for _, dp := range sum.DataPoints {
				v, _ := dp.Attributes.Value("error.type")
				types[v.AsString()] += dp.Value
			}
		}
	}

	return types
}

// failures returns how many peer failures were counted so far.
func (c *cluster) failures(t *testing.T) int64 {
	t.Helper()

	var total int64

	for _, n := range c.failuresByType(t) {
		total += n
	}

	return total
}

// accepting returns a peer answering 202.
func accepting() *peer {
	return &peer{script: []int{http.StatusAccepted}}
}

func TestThreeReplicas(t *testing.T) {
	t.Parallel()

	a, b, c := accepting(), accepting(), accepting()
	cl := newCluster(t, publishTo("key"), map[string]*peer{self: a, "10.0.0.2": b, "10.0.0.3": c})

	require.NoError(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")))
	assert.Equal(t, 1, a.count(), "the sender posts to itself, for its heartbeat's echo")
	assert.Equal(t, 1, b.count())
	assert.Equal(t, 1, c.count())
	assert.Equal(t, []string{"Bearer key"}, b.auth, "the first key is sent as a bearer token")
	assert.Zero(t, cl.failures(t))
}

func TestOnlyTheSenderAccepts(t *testing.T) {
	t.Parallel()

	refusing := func() *peer { return &peer{script: []int{http.StatusUnauthorized}} }
	cl := newCluster(
		t,
		publishTo("key"),
		map[string]*peer{self: accepting(), "10.0.0.2": refusing(), "10.0.0.3": refusing()},
	)

	err := cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict"))

	require.ErrorIs(t, err, httpbroadcast.ErrPeerRefused)
	assert.Contains(t, err.Error(), "10.0.0.2")
	assert.Contains(t, err.Error(), "10.0.0.3")
	assert.NotContains(t, err.Error(), self)
	assert.Equal(t, int64(2), cl.failures(t))
	assert.Equal(t, 2, cl.logs.failureLogs())
}

func TestOnePeerAcceptingIsEnough(t *testing.T) {
	t.Parallel()

	cl := newCluster(t, publishTo("key"), map[string]*peer{
		"10.0.0.2": accepting(),
		"10.0.0.3": {script: []int{http.StatusUnauthorized}},
	})

	require.NoError(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")))
	assert.Equal(t, int64(1), cl.failures(t), "the peer that refused is still counted")
}

func TestSingleReplica(t *testing.T) {
	t.Parallel()

	cl := newCluster(t, publishTo("key"), map[string]*peer{self: {script: []int{http.StatusServiceUnavailable}}})

	require.NoError(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")),
		"with no other peer, the sender's own answer doesn't matter")
}

func TestPeerThatWentAway(t *testing.T) {
	t.Parallel()

	gone := accepting()
	cl := newCluster(
		t,
		publishTo("key"),
		map[string]*peer{self: accepting(), "10.0.0.2": accepting(), "10.0.0.3": gone},
	)

	require.NoError(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")))

	cl.res.set(self, "10.0.0.2")

	require.NoError(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")))
	assert.Equal(t, 1, gone.count(), "the name is resolved again on every broadcast")
	assert.Equal(t, int32(2), cl.res.lookups.Load())
}

func TestPeerStillStartingIsRetried(t *testing.T) {
	t.Parallel()

	starting := &peer{script: []int{http.StatusServiceUnavailable, http.StatusAccepted}}
	cl := newCluster(t, publishTo("key"), map[string]*peer{"10.0.0.2": starting})

	require.NoError(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")))
	assert.Equal(t, 2, starting.count(), "one 503, then the frame delivered once")
}

func TestRetriesRunOut(t *testing.T) {
	t.Parallel()

	s := fastRetries()
	s.Publish.RetryAttempts = 2
	unready := &peer{script: []int{http.StatusServiceUnavailable}}
	cl := newClusterWith(t, publishTo("key"), s, 0, map[string]*peer{"10.0.0.2": unready})

	require.ErrorIs(
		t,
		cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")),
		httpbroadcast.ErrPeerRefused,
	)
	assert.Equal(t, 2, unready.count())
}

func TestRefusedConnectionIsRetried(t *testing.T) {
	t.Parallel()

	cl := newCluster(t, publishTo("key"), map[string]*peer{"10.0.0.2": accepting()})

	cl.res.set("10.0.0.2", "10.0.0.9")

	require.NoError(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")))
	assert.Equal(t, httpbroadcast.DefaultRetryAttempts, cl.net.dialled("10.0.0.9"),
		"a connection that never opened is tried every attempt")
}

func TestTimeoutAfterSendingIsNotRetried(t *testing.T) {
	t.Parallel()

	slow := &peer{script: []int{http.StatusAccepted}, release: make(chan struct{})}
	cl := newClusterWith(t, publishTo("key"), fastRetries(), 100*time.Millisecond, map[string]*peer{"10.0.0.2": slow})

	err := cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict"))

	require.Error(t, err)
	assert.Equal(t, 1, slow.count(), "the request was sent once and never again")
}

func TestPublishReturnsWhenItsContextEnds(t *testing.T) {
	t.Parallel()

	slow := &peer{script: []int{http.StatusAccepted}, release: make(chan struct{})}
	cl := newCluster(t, publishTo("key"), map[string]*peer{"10.0.0.2": slow})
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	require.ErrorIs(t, cl.pub.Publish(ctx, "cache.evict", frame(t, "cache.evict")), context.DeadlineExceeded)
	assert.Zero(t, cl.failures(t), "a post cut short by the broadcast's own context isn't the peer's failure")
	assert.Zero(t, cl.logs.failureLogs())
}

func TestNameResolvingToNothing(t *testing.T) {
	t.Parallel()

	cl := newCluster(t, publishTo("key"), map[string]*peer{})

	require.ErrorIs(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")), httpbroadcast.ErrNoPeers)

	cl.res.err = &net.DNSError{Err: "no such host", Name: "peers", IsNotFound: true}

	err := cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict"))

	require.ErrorIs(t, err, httpbroadcast.ErrNoPeers)
	assert.Contains(t, err.Error(), `"peers"`)
}

func TestResolverFailure(t *testing.T) {
	t.Parallel()

	errDNS := errors.New("dns down")
	cl := newCluster(t, publishTo("key"), map[string]*peer{})

	cl.res.err = errDNS

	require.ErrorIs(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")), errDNS)
}

func TestTLSNeedsAServerName(t *testing.T) {
	t.Parallel()

	cfg := publishTo("key")
	cfg.TLS = tlsconfig.ClientConfig{Enabled: true, CA: configvalue.Literal(newAuthority(t).certPEM)}
	backend, err := httpbroadcast.New(httpbroadcast.Settings{}, httpbroadcast.Params{
		Config:         httpbroadcast.Config{Publish: cfg, Subscribe: subscribeOn("key")},
		ServerProvider: servers(),
		ClientProvider: newNetwork().clients(),
	})
	require.NoError(t, err)

	_, err = backend.OpenPublisher(t.Context())

	require.Error(t, err)
	assert.Contains(t, err.Error(), "http.publish.tls.server_name")
}

func TestStagedSectionIsReportedUnderItsKeys(t *testing.T) {
	t.Parallel()

	backend, err := httpbroadcast.New(httpbroadcast.Settings{}, httpbroadcast.Params{
		Config:         httpbroadcast.Config{},
		ServerProvider: servers(),
		ClientProvider: newNetwork().clients(),
	})
	require.NoError(t, err, "building an incomplete section reports nothing")

	_, err = backend.OpenPublisher(t.Context())

	require.Error(t, err)
	assert.Contains(t, err.Error(), "http.publish.service")
	assert.Contains(t, err.Error(), "http.publish.port")
}

// logRecorder is a slog.Handler counting records by message.
type logRecorder struct {
	mu       sync.Mutex
	messages map[string]int
}

// Enabled reports true.
func (*logRecorder) Enabled(context.Context, slog.Level) bool {
	return true
}

// Handle counts rec's message.
func (l *logRecorder) Handle(_ context.Context, rec slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.messages == nil {
		l.messages = map[string]int{}
	}

	l.messages[rec.Message]++

	return nil
}

// WithAttrs returns l.
func (l *logRecorder) WithAttrs([]slog.Attr) slog.Handler {
	return l
}

// WithGroup returns l.
func (l *logRecorder) WithGroup(string) slog.Handler {
	return l
}

// failureLogs returns how many records reported a peer not accepting frames.
func (l *logRecorder) failureLogs() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.messages["broadcast peer not accepting frames"]
}

func TestStartingPeerDoesntHoldUpABroadcast(t *testing.T) {
	t.Parallel()

	_, startingURL := opened(t, subscribeOn("key"), "http")
	healthy := accepting()
	cl := newClusterWith(t, publishTo("key"), fastRetries(), 30*time.Second, map[string]*peer{"10.0.0.3": healthy})
	addr, err := net.ResolveTCPAddr("tcp", strings.TrimSuffix(strings.TrimPrefix(startingURL, "http://"), "/"))
	require.NoError(t, err)

	cl.net.route("10.0.0.2", addr)
	cl.res.set("10.0.0.2", "10.0.0.3")

	start := time.Now()

	require.NoError(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")))
	assert.Less(t, time.Since(start), 2*time.Second, "the starting peer answered 503 at once, within the retry budget")
	assert.Equal(t, 1, healthy.count())
	assert.Equal(t, map[string]int64{"unavailable": 1}, cl.failuresByType(t))
}

func TestDualStackPeerGetsEachFrameOnce(t *testing.T) {
	t.Parallel()

	pod := accepting()
	cl := newCluster(t, publishTo("key"), map[string]*peer{"10.0.0.2": pod})
	addr, err := net.ResolveTCPAddr("tcp", "127.0.0.1:1")
	require.NoError(t, err)

	cl.net.route("fd00::2", addr)
	cl.res.set("10.0.0.2", "fd00::2")

	require.NoError(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")))
	assert.Equal(t, 1, pod.count())
	assert.Zero(t, cl.net.dialled("fd00::2"), "IPv4 addresses win when the answer has any")
}

func TestIPv6OnlyPeersAreAllPosted(t *testing.T) {
	t.Parallel()

	a, b := accepting(), accepting()

	require.NoError(t, newCluster(t, publishTo("key"), map[string]*peer{"fd00::2": a, "fd00::3": b}).pub.Publish(
		t.Context(), "cache.evict", frame(t, "cache.evict")))
	assert.Equal(t, 1, a.count())
	assert.Equal(t, 1, b.count())
}

func TestFailuresCarryTheirCause(t *testing.T) {
	t.Parallel()

	for _, attempts := range []int{1, 3} {
		t.Run(strconv.Itoa(attempts), func(t *testing.T) {
			t.Parallel()

			s := fastRetries()
			s.Publish.RetryAttempts = attempts
			cl := newClusterWith(t, publishTo("key"), s, 0, map[string]*peer{
				"10.0.0.2": {script: []int{http.StatusUnauthorized}},
				"10.0.0.3": {script: []int{http.StatusServiceUnavailable}},
			})

			cl.res.set("10.0.0.2", "10.0.0.3", "10.0.0.9")

			require.Error(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")))
			assert.Equal(t, map[string]int64{"refused": 1, "unavailable": 1, "dial_failed": 1}, cl.failuresByType(t))
		})
	}
}

func TestPeerFailureEpisodeLogsOnce(t *testing.T) {
	t.Parallel()

	flaky := &peer{script: []int{
		http.StatusUnauthorized, http.StatusUnauthorized, http.StatusUnauthorized,
		http.StatusAccepted,
		http.StatusUnauthorized,
	}}
	cl := newCluster(t, publishTo("key"), map[string]*peer{"10.0.0.2": flaky})

	for range 3 {
		require.Error(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")))
	}

	assert.Equal(t, 1, cl.logs.failureLogs(), "a burst logs once")
	assert.Equal(t, int64(3), cl.failures(t), "every failure is counted")

	require.NoError(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")))
	require.Error(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")))
	assert.Equal(t, 2, cl.logs.failureLogs(), "a 202 ends the episode")
}

func TestGonePeerIsForgotten(t *testing.T) {
	t.Parallel()

	recycled := &peer{script: []int{http.StatusUnauthorized}}
	cl := newCluster(t, publishTo("key"), map[string]*peer{"10.0.0.2": recycled, "10.0.0.3": accepting()})

	cl.res.set("10.0.0.2")
	require.Error(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")))

	cl.res.set("10.0.0.3")
	require.NoError(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")))

	cl.res.set("10.0.0.2")
	require.Error(t, cl.pub.Publish(t.Context(), "cache.evict", frame(t, "cache.evict")))
	assert.Equal(t, 2, cl.logs.failureLogs(),
		"the address left the answer, so the pod reusing it starts a new run")
}
