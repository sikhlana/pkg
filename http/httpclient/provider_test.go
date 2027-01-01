package httpclient_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// ok is a handler that answers "ok".
var ok = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
	_, _ = io.WriteString(w, "ok")
})

// withProxy returns a Spec whose proxy URL is the literal rawURL.
func withProxy(rawURL string, noProxy ...string) httpclient.Spec {
	return httpclient.Spec{
		Config: httpclient.Config{Proxy: httpclient.ProxyConfig{URL: configvalue.Literal(rawURL), NoProxy: noProxy}},
	}
}

// withProxyFile returns a Spec whose proxy URL is read from path.
func withProxyFile(path string) httpclient.Spec {
	return httpclient.Spec{Config: httpclient.Config{Proxy: httpclient.ProxyConfig{URL: fileURI[string](path)}}}
}

// reloading returns spec with a 10ms reload interval, so a test sees a rotated file 20ms later.
func reloading(spec httpclient.Spec) httpclient.Spec {
	spec.ReloadInterval = 10 * time.Millisecond

	return spec
}

func TestProviderTimeoutBoundsASlowResponse(t *testing.T) {
	t.Parallel()

	srv := server(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	}))

	c := build(t, httpclient.Spec{Timeout: 100 * time.Millisecond}, nil)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	require.NoError(t, err)

	start := time.Now()
	resp, err := c.Do(req)

	if resp != nil {
		_ = resp.Body.Close()
	}

	require.Error(t, err)

	netErr, isNetErr := errors.AsType[net.Error](err)
	require.True(t, isNetErr)
	assert.True(t, netErr.Timeout())
	assert.Less(t, time.Since(start), 900*time.Millisecond)
}

func TestProviderTimeoutBoundsASlowBody(t *testing.T) {
	t.Parallel()

	srv := server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		http.NewResponseController(w).Flush()

		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
			_, _ = io.WriteString(w, "late")
		}
	}))

	c := build(t, httpclient.Spec{Timeout: 100 * time.Millisecond}, nil)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	require.NoError(t, err)

	start := time.Now()

	resp, err := c.Do(req)
	require.NoError(t, err)

	defer resp.Body.Close()

	_, err = io.ReadAll(resp.Body)

	require.Error(t, err)
	assert.Less(t, time.Since(start), 900*time.Millisecond)
}

// gate holds requests until size of them are waiting, then lets them all through together.
type gate struct {
	size int

	mu      sync.Mutex
	waiting int
	open    chan struct{}
}

func newGate(size int) *gate {
	return &gate{size: size, open: make(chan struct{})}
}

// wait blocks until size callers, this one included, are waiting.
func (g *gate) wait() {
	g.mu.Lock()

	g.waiting++
	open := g.open

	if g.waiting == g.size {
		close(g.open)

		g.waiting = 0
		g.open = make(chan struct{})
	}

	g.mu.Unlock()

	<-open
}

// batch sends n concurrent requests to rawURL with c, reading each body to the end, and returns how many reused a
// connection.
func batch(t *testing.T, c *http.Client, rawURL string, n int) int32 {
	t.Helper()

	var (
		reused atomic.Int32
		wg     sync.WaitGroup
	)

	errs := make(chan error, n)

	for range n {
		wg.Go(func() {
			trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
				if info.Reused {
					reused.Add(1)
				}
			}}

			errs <- fetch(httptrace.WithClientTrace(t.Context(), trace), c, rawURL)
		})
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}

	return reused.Load()
}

// fetch requests rawURL with c and reads the body to the end. It asserts nothing, so goroutines can call it.
func fetch(ctx context.Context, c *http.Client, rawURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}

	resp, err := c.Do(req)
	if err != nil {
		return err
	}

	defer resp.Body.Close()

	_, err = io.Copy(io.Discard, resp.Body)

	return err
}

func TestProviderIdleConnsPerHost(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		perHost int
		reused  int32
	}{
		"raised to 16": {perHost: 16, reused: 16},
		"net/http's 2": {perHost: 0, reused: 2},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			g := newGate(16)
			srv := server(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { g.wait() }))
			c := build(t, httpclient.Spec{MaxIdleConnsPerHost: tt.perHost}, nil)

			assert.Zero(t, batch(t, c, srv.URL, 16), "the first batch dials")
			assert.Equal(t, tt.reused, batch(t, c, srv.URL, 16))
		})
	}
}

func TestProviderMaxConnsPerHostSerialisesRequests(t *testing.T) {
	t.Parallel()

	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	srv := server(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		arrived <- struct{}{}

		<-release
	}))
	c := build(t, httpclient.Spec{MaxConnsPerHost: 1}, nil)

	errs := make(chan error, 2)

	for range 2 {
		go func() { errs <- fetch(t.Context(), c, srv.URL) }()
	}

	<-arrived

	select {
	case <-arrived:
		assert.Fail(t, "the second request reached the server while the first held the only connection")
	case <-time.After(100 * time.Millisecond):
	}

	close(release)

	for range 2 {
		require.NoError(t, <-errs)
	}
}

// tlsClient returns a Spec trusting a's CA, verifying servers as 127.0.0.1.
func tlsClient(a authority) httpclient.Spec {
	return httpclient.Spec{Config: httpclient.Config{TLS: tlsconfig.ClientConfig{
		Enabled:    true,
		CA:         configvalue.Literal(a.pem),
		ServerName: "127.0.0.1",
	}}}
}

func TestProviderTrustsAPrivateCA(t *testing.T) {
	t.Parallel()

	a := newAuthority(t)
	srv := tlsServer(t, a, ok)

	status, body := get(t, build(t, tlsClient(a), nil), srv.URL)

	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "ok", body)
}

func TestProviderNegotiatesHTTP2WithCustomTLS(t *testing.T) {
	t.Parallel()

	a := newAuthority(t)
	srv := tlsServer(t, a, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Proto)
	}))

	_, body := get(t, build(t, tlsClient(a), nil), srv.URL)

	assert.Equal(t, "HTTP/2.0", body)
}

func TestProviderFailsOnAnUnreadableCA(t *testing.T) {
	t.Parallel()

	spec := httpclient.Spec{Config: httpclient.Config{TLS: tlsconfig.ClientConfig{
		Enabled: true,
		CA:      fileURI[[]byte](t.TempDir() + "/missing.pem"),
	}}}

	_, err := httpclient.NewProvider(httpclient.ProviderParams{})(spec)

	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestProviderIgnoresTheEnvironmentsProxy(t *testing.T) {
	p := newProxy(t, "env")

	t.Setenv("HTTP_PROXY", p.url(nil))
	t.Setenv("HTTPS_PROXY", p.url(nil))
	t.Setenv("http_proxy", p.url(nil))
	t.Setenv("https_proxy", p.url(nil))

	c := build(t, httpclient.Spec{}, nil)

	assert.Nil(t, chooseProxy(t, c, "http://example.test/"))
	assert.Nil(t, chooseProxy(t, c, "https://example.test/"))
}

func TestProviderSendsRequestsThroughTheConfiguredProxy(t *testing.T) {
	t.Parallel()

	p := newProxy(t, "a")

	status, body := get(t, build(t, withProxy(p.url(nil)), nil), "http://example.test/")

	hosts, _ := p.seen()

	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "via a", body)
	assert.Equal(t, []string{"example.test"}, hosts)
}

func TestProviderBypassesNoProxyHosts(t *testing.T) {
	t.Parallel()

	p := newProxy(t, "a")
	c := build(t, withProxy(p.url(nil), "bypass.test"), nil)

	assert.Nil(t, chooseProxy(t, c, "http://bypass.test/"))
	assert.Nil(t, chooseProxy(t, c, "http://api.bypass.test/"))
	assert.Equal(t, p.url(nil), chooseProxy(t, c, "http://example.test/").String())
	assert.Equal(t, p.url(nil), chooseProxy(t, c, "https://example.test/").String())
}

func TestProviderSendsLoopbackTargetsDirect(t *testing.T) {
	t.Parallel()

	p := newProxy(t, "a")
	srv := server(t, ok)
	c := build(t, withProxy(p.url(nil)), nil)

	status, body := get(t, c, srv.URL)

	hosts, _ := p.seen()

	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "ok", body)
	assert.Empty(t, hosts)
	assert.Nil(t, chooseProxy(t, c, "http://localhost:8080/"))
}

func TestProviderFailsOnAnInvalidProxyURL(t *testing.T) {
	t.Parallel()

	for _, rawURL := range []string{
		"ftp://proxy.test", "http://", "http://:3128", "socks5://alice:s3cret@:1080", "not a url", "://proxy.test",
	} {
		t.Run(rawURL, func(t *testing.T) {
			t.Parallel()

			_, err := httpclient.NewProvider(httpclient.ProviderParams{})(withProxy(rawURL))

			require.ErrorIs(t, err, httpclient.ErrInvalidProxyURL)
		})
	}
}

func TestProviderReadsAProxyFileEndingInANewline(t *testing.T) {
	t.Parallel()

	p := newProxy(t, "a")
	path := writeProxyFile(t, t.TempDir(), p.url(nil)+"\r\n")

	_, body := get(t, build(t, withProxyFile(path), nil), "http://example.test/")

	assert.Equal(t, "via a", body)
}

func TestProviderPicksUpNewProxyCredentials(t *testing.T) {
	t.Parallel()

	p := newProxy(t, "a")
	dir := t.TempDir()
	path := writeProxyFile(t, dir, p.url(url.UserPassword("alice", "0ld"))+"\n")
	c := build(t, reloading(withProxyFile(path)), nil)

	get(t, c, "http://example.test/")
	writeProxyFile(t, dir, p.url(url.UserPassword("alice", "n3w"))+"\n")
	time.Sleep(20 * time.Millisecond)
	get(t, c, "http://example.test/")

	_, users := p.seen()

	assert.Equal(t, []string{"alice:0ld", "alice:n3w"}, users)
}

func TestProviderKeepsTheLastProxyOnABrokenRotation(t *testing.T) {
	t.Parallel()

	for _, broken := range []string{"not a url", "http://:3128"} {
		t.Run(broken, func(t *testing.T) {
			t.Parallel()

			p := newProxy(t, "a")
			rec := newRecorder()
			dir := t.TempDir()
			path := writeProxyFile(t, dir, p.url(nil))
			c := build(t, reloading(withProxyFile(path)), slog.New(rec))

			writeProxyFile(t, dir, broken)
			time.Sleep(20 * time.Millisecond)

			_, body := get(t, c, "http://example.test/")

			assert.Equal(t, "via a", body)

			warning, found := rec.find("parsing proxy url failed, keeping the last good one")
			require.True(t, found)
			assert.Equal(t, slog.LevelWarn, warning.Level)
			assert.Contains(t, warning.Attrs["error"], httpclient.ErrInvalidProxyURL.Error())
		})
	}
}

func TestProviderFailsOnAMissingProxyFile(t *testing.T) {
	t.Parallel()

	_, err := httpclient.NewProvider(httpclient.ProviderParams{})(withProxyFile(t.TempDir() + "/missing"))

	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestProviderKeepsProxyCredentialsOutOfErrors(t *testing.T) {
	t.Parallel()

	_, err := httpclient.NewProvider(httpclient.ProviderParams{})(withProxy("ftp://user:s3cret@proxy.test"))

	require.ErrorIs(t, err, httpclient.ErrInvalidProxyURL)
	assert.NotContains(t, err.Error(), "user")
	assert.NotContains(t, err.Error(), "s3cret")
}

func TestProviderKeepsProxyCredentialsOutOfRecords(t *testing.T) {
	t.Parallel()

	p := newProxy(t, "a")
	rec := newRecorder()
	dir := t.TempDir()
	path := writeProxyFile(t, dir, p.url(url.UserPassword("alice", "s3cret")))
	c := build(t, reloading(withProxyFile(path)), slog.New(rec))

	for _, contents := range []string{p.url(url.UserPassword("alice", "n3wpass")), "ftp://alice:wr0ng@proxy.test"} {
		writeProxyFile(t, dir, contents)
		time.Sleep(20 * time.Millisecond)
		get(t, c, "http://example.test/")
	}

	records := rec.all()

	require.NotEmpty(t, records)

	for _, r := range records {
		text := r.Message

		var textSb439 strings.Builder

		for k, v := range r.Attrs {
			textSb439.WriteString(" " + k + "=" + v)
		}

		text += textSb439.String()

		for _, secret := range []string{"alice", "s3cret", "n3wpass", "wr0ng"} {
			assert.NotContains(t, text, secret)
		}
	}
}

func TestProviderRecordsCarryTheClientName(t *testing.T) {
	t.Parallel()

	p := newProxy(t, "a")
	rec := newRecorder()
	dir := t.TempDir()
	path := writeProxyFile(t, dir, p.url(nil))
	c := build(t, reloading(withProxyFile(path)), slog.New(rec), httpclient.WithName("billing"))

	writeProxyFile(t, dir, newProxy(t, "b").url(nil))
	time.Sleep(20 * time.Millisecond)
	get(t, c, "http://example.test/")

	reloaded, found := rec.find("proxy url reloaded")
	require.True(t, found)
	assert.Equal(t, "billing", reloaded.Attrs["client"])
}

func TestProviderLogsNoRequests(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	srv := server(t, ok)
	c := build(t, httpclient.Spec{}, slog.New(rec), httpclient.WithName("billing"))

	get(t, c, srv.URL)

	assert.Empty(t, rec.all())
}

func TestProviderReloadIntervalRotatesToASecondProxy(t *testing.T) {
	t.Parallel()

	first, second := newProxy(t, "a"), newProxy(t, "b")
	dir := t.TempDir()
	path := writeProxyFile(t, dir, first.url(nil))
	c := build(t, reloading(withProxyFile(path)), nil)

	_, body := get(t, c, "http://example.test/")
	assert.Equal(t, "via a", body)

	writeProxyFile(t, dir, second.url(nil))
	time.Sleep(20 * time.Millisecond)

	_, body = get(t, c, "http://example.test/")
	assert.Equal(t, "via b", body)
}

func TestProviderFailsOnANegativeReloadInterval(t *testing.T) {
	t.Parallel()

	path := writeProxyFile(t, t.TempDir(), "http://proxy.test:3128")

	spec := withProxyFile(path)
	spec.ReloadInterval = -time.Second

	_, err := httpclient.NewProvider(httpclient.ProviderParams{})(spec)

	require.Error(t, err)
	assert.Equal(t, []string{"Settings.ReloadInterval"}, keys(t, err))
}

func TestProviderSkipsANilOption(t *testing.T) {
	t.Parallel()

	c, err := httpclient.NewProvider(httpclient.ProviderParams{})(httpclient.Spec{}, nil, httpclient.WithName("x"))

	require.NoError(t, err)
	assert.NotNil(t, c)
}

func TestProviderBuildsWhenDefaultTransportIsReplaced(t *testing.T) {
	original := http.DefaultTransport

	t.Cleanup(func() { http.DefaultTransport = original }) //nolint:reassign // restores the swap below

	//nolint:reassign // stands in for a mocking library replacing it
	http.DefaultTransport = roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("mocked")
	})

	srv := server(t, ok)
	c := build(t, httpclient.Spec{}, nil)

	transport, isTransport := c.Transport.(*http.Transport)
	require.True(t, isTransport)

	assert.True(t, transport.ForceAttemptHTTP2)
	assert.Equal(t, 100, transport.MaxIdleConns)
	assert.Equal(t, 90*time.Second, transport.IdleConnTimeout)
	assert.Equal(t, 10*time.Second, transport.TLSHandshakeTimeout)
	assert.Equal(t, time.Second, transport.ExpectContinueTimeout)

	status, body := get(t, c, srv.URL)

	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "ok", body)
}
