package httpclient_test

import (
	"encoding/base64"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpclient"
)

// tunnelled is a target that only a tunnel's server answers for, over HTTP/2.
const tunnelled = "https://api.example.test/"

// tunnel is a CONNECT proxy that joins every tunnel to one server, whatever host is asked for, and records the
// credentials each was opened with.
type tunnel struct {
	srv *httptest.Server

	mu    sync.Mutex
	users []string
}

// newTunnel starts a tunnel to addr on 127.0.0.1:0, and closes it at the end of the test.
func newTunnel(t *testing.T, addr string) *tunnel {
	t.Helper()

	p := &tunnel{}
	p.srv = server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(r.Header.Get("Proxy-Authorization"), "Basic "))

		p.mu.Lock()
		p.users = append(p.users, string(user))
		p.mu.Unlock()

		up, err := new(net.Dialer).DialContext(r.Context(), "tcp", addr)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)

			return
		}

		down, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			_ = up.Close()

			return
		}

		_, _ = io.WriteString(down, "HTTP/1.1 200 OK\r\n\r\n")

		go func() { _, _ = io.Copy(up, down); _ = up.Close() }()
		go func() { _, _ = io.Copy(down, up); _ = down.Close() }()
	}))

	return p
}

// url returns the tunnel's URL, with user information when user isn't nil.
func (p *tunnel) url(user *url.Userinfo) string {
	return (&url.URL{Scheme: "http", User: user, Host: p.srv.Listener.Addr().String()}).String()
}

// opened returns the user:password each tunnel was opened with, empty for none.
func (p *tunnel) opened() []string {
	p.mu.Lock()
	defer p.mu.Unlock()

	return slices.Clone(p.users)
}

// rotation is a client that reads its proxy URL from a file and has an HTTP/2 connection open through first.
type rotation struct {
	client        *http.Client
	first, second *tunnel
	records       *recorder
	dir           string
}

// newRotation returns a rotation to a server answering with h, its file holding first's URL with user. The client is
// built by a Provider with p, logging to the rotation's records.
func newRotation(t *testing.T, h http.HandlerFunc, user *url.Userinfo, p httpclient.ProviderParams) *rotation {
	t.Helper()

	a := newAuthority(t)
	addr := tlsServer(t, a, h).Listener.Addr().String()
	r := &rotation{first: newTunnel(t, addr), second: newTunnel(t, addr), records: newRecorder(), dir: t.TempDir()}

	spec := reloading(tlsClient(a))
	spec.Config.Proxy = withProxyFile(writeProxyFile(t, r.dir, r.first.url(user))).Config.Proxy
	p.Logger = slog.New(r.records)

	c, err := httpclient.NewProvider(p)(spec)
	require.NoError(t, err)

	r.client = c

	t.Cleanup(c.CloseIdleConnections)
	get(t, c, tunnelled)
	require.Len(t, r.first.opened(), 1)

	return r
}

// rotate rewrites the proxy file and waits until the client may check it again.
func (r *rotation) rotate(t *testing.T, contents string) {
	t.Helper()

	writeProxyFile(t, r.dir, contents)
	time.Sleep(20 * time.Millisecond)
}

// proto is a handler that answers with the request's protocol.
func proto(w http.ResponseWriter, r *http.Request) {
	_, _ = io.WriteString(w, r.Proto)
}

func TestRotatedProxyReplacesAnOpenHTTP2Connection(t *testing.T) {
	t.Parallel()

	r := newRotation(t, proto, nil, httpclient.ProviderParams{})

	r.rotate(t, r.second.url(nil))

	for range 3 {
		_, body := get(t, r.client, tunnelled)

		assert.Equal(t, "HTTP/2.0", body)
	}

	assert.Len(t, r.first.opened(), 1)
	assert.Len(t, r.second.opened(), 1, "the new connection is reused too")

	_, reloaded := r.records.find("proxy url reloaded")

	assert.True(t, reloaded)
}

func TestRotatedProxyCredentialsReplaceAnOpenHTTP2Connection(t *testing.T) {
	t.Parallel()

	r := newRotation(t, proto, url.UserPassword("alice", "0ld"), httpclient.ProviderParams{})

	r.rotate(t, r.first.url(url.UserPassword("alice", "n3w")))
	get(t, r.client, tunnelled)

	assert.Equal(t, []string{"alice:0ld", "alice:n3w"}, r.first.opened())
}

func TestBrokenProxyRotationKeepsAnOpenHTTP2Connection(t *testing.T) {
	t.Parallel()

	r := newRotation(t, proto, nil, httpclient.ProviderParams{})

	r.rotate(t, "not a url")
	get(t, r.client, tunnelled)

	_, warned := r.records.find("parsing proxy url failed, keeping the last good one")

	assert.True(t, warned)
	assert.Len(t, r.first.opened(), 1)
}

func TestProxyRotationLeavesARequestInFlight(t *testing.T) {
	t.Parallel()

	finish := make(chan struct{})
	r := newRotation(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			_ = http.NewResponseController(w).Flush()

			<-finish
		}

		_, _ = io.WriteString(w, "done")
	}, nil, httpclient.ProviderParams{})

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tunnelled+"slow", nil)
	require.NoError(t, err)

	slow, err := r.client.Do(req)
	require.NoError(t, err)

	defer slow.Body.Close()

	r.rotate(t, r.second.url(nil))
	get(t, r.client, tunnelled)
	assert.Len(t, r.second.opened(), 1)

	close(finish)

	body, err := io.ReadAll(slow.Body)

	require.NoError(t, err)
	assert.Equal(t, "done", string(body))
	assert.Len(t, r.first.opened(), 1)
}

func TestProxyRotationUnderConcurrentRequests(t *testing.T) {
	t.Parallel()

	r := newRotation(t, proto, nil, httpclient.ProviderParams{})

	writeProxyFile(t, r.dir, r.second.url(nil))

	var (
		wg       sync.WaitGroup
		errs     = make([]error, 8)
		deadline = time.Now().Add(5 * time.Second)
	)

	for i := range errs {
		wg.Go(func() {
			for errs[i] == nil && len(r.second.opened()) == 0 && time.Now().Before(deadline) {
				var resp *http.Response

				if resp, errs[i] = r.client.Get(tunnelled); errs[i] == nil {
					errs[i] = resp.Body.Close()
				}
			}
		})
	}

	wg.Wait()

	for _, err := range errs {
		require.NoError(t, err)
	}

	require.NotEmpty(t, r.second.opened())

	// A request that raced the rotation may have opened one more tunnel through first; none sent since does.
	before := len(r.first.opened())

	for range 5 {
		r.client.CloseIdleConnections()
		get(t, r.client, tunnelled)
	}

	assert.Len(t, r.first.opened(), before)
}

func TestCloseIdleConnectionsReachesARotatingProxysTransport(t *testing.T) {
	t.Parallel()

	for name, params := range map[string]httpclient.ProviderParams{
		"plain":        {},
		"instrumented": {TracerProvider: newTelemetryRecorder(t).tp},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r := newRotation(t, proto, nil, params)

			r.client.CloseIdleConnections()
			get(t, r.client, tunnelled)

			assert.Len(t, r.first.opened(), 2)
		})
	}
}
