package httpclient_test

import (
	"context"
	"errors"
	"maps"
	"net"
	"net/http"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// farSide is a dialer's backend whose far side is a network of its own: the addresses in hosts are the only ones there,
// under names that resolve nowhere else, each standing for a server of the test's. It counts its dials by address, so a
// connection that doesn't go through it either fails or goes uncounted.
type farSide struct {
	hosts map[string]string

	mu    sync.Mutex
	dials map[string]int
}

func (*farSide) Open(context.Context) error { return nil }

func (*farSide) Close(context.Context) error { return nil }

func (f *farSide) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	f.mu.Lock()

	if f.dials == nil {
		f.dials = map[string]int{}
	}

	f.dials[addr]++
	server, known := f.hosts[addr]
	f.mu.Unlock()

	if !known {
		return nil, &net.DNSError{Err: "no such host on the far side", Name: addr, IsNotFound: true}
	}

	return (&net.Dialer{}).DialContext(ctx, network, server)
}

// dialled returns how often each address was dialled.
func (f *farSide) dialled() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return maps.Clone(f.dials)
}

// silent is a dialer's backend that never answers.
type silent struct{ farSide }

func (*silent) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	<-ctx.Done()

	return nil, ctx.Err()
}

// through returns an app's dialers, one named private over b.
func through(t *testing.T, b dialer.Backend) *dialer.Dialers {
	t.Helper()

	dialers, err := dialer.New(dialer.Params{
		Lifecycle: fxtest.NewLifecycle(t),
		Backends:  map[string]dialer.Backend{"private": b},
	})
	require.NoError(t, err)

	return dialers
}

// private returns spec with its client on the dialer named private.
func private(spec httpclient.Spec) httpclient.Spec {
	spec.Config.Dialer = "private"

	return spec
}

// buildThrough builds a client for spec in an app with dialers.
func buildThrough(t *testing.T, dialers *dialer.Dialers, spec httpclient.Spec) *http.Client {
	t.Helper()

	c, err := httpclient.NewProvider(httpclient.ProviderParams{Dialers: dialers})(spec)
	require.NoError(t, err)

	return c
}

func TestDialerCarriesHTTPAndHTTPS(t *testing.T) {
	t.Parallel()

	a := newAuthority(t)
	plain := server(t, ok)
	secure := tlsServer(t, a, ok, "api.invalid")
	far := &farSide{hosts: map[string]string{
		"api.invalid:80":  plain.Listener.Addr().String(),
		"api.invalid:443": secure.Listener.Addr().String(),
	}}

	c := buildThrough(t, through(t, far), private(httpclient.Spec{
		Config: httpclient.Config{TLS: tlsconfig.ClientConfig{Enabled: true, CA: configvalue.Literal(a.pem)}},
	}))

	status, body := get(t, c, "http://api.invalid/")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "ok", body)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://api.invalid/", nil)
	require.NoError(t, err)

	resp, err := c.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 2, resp.ProtoMajor, "HTTP/2, which the server offers")
	assert.Equal(t, map[string]int{"api.invalid:80": 1, "api.invalid:443": 1}, far.dialled())
}

func TestDialerThatNeverAnswersEndsAtTheDialTimeout(t *testing.T) {
	t.Parallel()

	c := buildThrough(t, through(t, &silent{}), private(httpclient.Spec{
		Timeout: time.Minute, DialTimeout: 200 * time.Millisecond,
	}))

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://api.invalid/", nil)
	require.NoError(t, err)

	start := time.Now()
	resp, err := c.Do(req)

	if resp != nil {
		_ = resp.Body.Close()
	}

	require.ErrorContains(t, err, "dialer private")
	assert.Less(t, time.Since(start), 10*time.Second, "not the exchange's timeout")

	netErr, isNetErr := errors.AsType[net.Error](err)
	require.True(t, isNetErr)
	assert.True(t, netErr.Timeout(), "as a direct dial past its timeout is")
}

func TestDialerThatIsntThereFailsTheBuildWithTheOtherProblems(t *testing.T) {
	t.Parallel()

	far := &farSide{}
	spec := httpclient.Spec{
		Config: httpclient.Config{
			Dialer: "privat",
			TLS:    tlsconfig.ClientConfig{Enabled: true, Cert: configvalue.Literal([]byte("x"))},
		},
		DialTimeout: -time.Second,
	}

	_, err := httpclient.NewProvider(httpclient.ProviderParams{Dialers: through(t, far)})(spec)

	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	require.ErrorContains(t, err, `dialer: unknown dialer: "privat"; defined: private`)
	assert.Empty(t, far.dialled())

	errs, isErrors := errors.AsType[configvalidator.Errors](err)
	require.True(t, isErrors)

	var keys []string

	for _, e := range errs {
		violation, isViolation := errors.AsType[*configvalidator.Error](e)
		require.True(t, isViolation)

		keys = append(keys, violation.Key)
	}

	assert.Equal(t, []string{"tls", "dialer", "Settings.DialTimeout"}, keys)
}

func TestDialerNamedInAnAppWithNone(t *testing.T) {
	t.Parallel()

	_, err := httpclient.NewProvider(httpclient.ProviderParams{})(private(httpclient.Spec{}))

	require.ErrorIs(t, err, dialer.ErrUnknownDialer)
	assert.ErrorContains(t, err, `dialer: unknown dialer: "private"`)
}

func TestDialerCarriesTheWayToAProxy(t *testing.T) {
	t.Parallel()

	p := newProxy(t, "far")
	bypassed := server(t, ok)
	far := &farSide{hosts: map[string]string{
		"proxy.invalid:3128": p.srv.Listener.Addr().String(),
		"direct.invalid:80":  bypassed.Listener.Addr().String(),
		"localhost:80":       bypassed.Listener.Addr().String(),
	}}

	c := buildThrough(t, through(t, far), private(withProxy("http://proxy.invalid:3128", "direct.invalid")))

	_, body := get(t, c, "http://example.test/")
	assert.Equal(t, "via far", body)

	hosts, _ := p.seen()
	assert.Equal(t, []string{"example.test"}, hosts)

	_, body = get(t, c, "http://direct.invalid/")
	assert.Equal(t, "ok", body, "a host that bypasses the proxy")

	_, body = get(t, c, "http://localhost/")
	assert.Equal(t, "ok", body, "the far side's own loopback address")

	assert.Equal(t, map[string]int{"proxy.invalid:3128": 1, "direct.invalid:80": 1, "localhost:80": 1}, far.dialled())
}

func TestDialerCarriesTheWayToARotatedProxy(t *testing.T) {
	t.Parallel()

	first, second := newProxy(t, "first"), newProxy(t, "second")
	far := &farSide{hosts: map[string]string{
		"first.invalid:3128":  first.srv.Listener.Addr().String(),
		"second.invalid:3128": second.srv.Listener.Addr().String(),
	}}

	dir := t.TempDir()
	c := buildThrough(t, through(t, far),
		private(reloading(withProxyFile(writeProxyFile(t, dir, "http://first.invalid:3128")))))

	_, body := get(t, c, "http://example.test/")
	assert.Equal(t, "via first", body)

	writeProxyFile(t, dir, "http://second.invalid:3128")

	require.Eventually(t, func() bool {
		_, body = get(t, c, "http://example.test/")

		return body == "via second"
	}, 5*time.Second, 10*time.Millisecond)

	assert.Equal(t, map[string]int{"first.invalid:3128": 1, "second.invalid:3128": 1}, far.dialled())
}

// dialFunc returns what identifies the function c's transport dials with.
func dialFunc(t *testing.T, c *http.Client) uintptr {
	t.Helper()

	transport, isTransport := c.Transport.(*http.Transport)
	require.True(t, isTransport)

	return reflect.ValueOf(transport.DialContext).Pointer()
}

func TestClientWithNoDialerDialsAsItDidBefore(t *testing.T) {
	t.Parallel()

	far := &farSide{}
	c := buildThrough(t, through(t, far), httpclient.Spec{})

	assert.Equal(t, reflect.ValueOf((&net.Dialer{}).DialContext).Pointer(), dialFunc(t, c), "net.Dialer's own")
	assert.NotEqual(t, dialFunc(t, c), dialFunc(t, buildThrough(t, through(t, far), private(httpclient.Spec{}))),
		"which a dialer replaces")

	_, body := get(t, c, server(t, ok).URL)
	assert.Equal(t, "ok", body)
	assert.Empty(t, far.dialled())
}

func TestNamedClientThroughTheAppsDialer(t *testing.T) {
	t.Parallel()

	far := &farSide{hosts: map[string]string{"api.invalid:80": server(t, ok).Listener.Addr().String()}}

	type clients struct {
		fx.In

		Billing *http.Client `name:"httpclient:client:billing"`
	}

	var got clients

	app := fxtest.New(t,
		httpclient.Module,
		httpclient.ProvideClient("billing", func() httpclient.Spec { return private(httpclient.Spec{}) }),
		fx.Populate(&got),
		dialer.Module,
		dialer.ProvideBackend("far", func() func(string, struct{}) *farSide {
			return func(string, struct{}) *farSide { return far }
		}),
		dialer.ProvideConfig(func() dialer.Config[struct{}] { return dialer.Config[struct{}]{"private": {}} }),
	)
	app.RequireStart()

	_, body := get(t, got.Billing, "http://api.invalid/")
	assert.Equal(t, "ok", body)
	assert.Equal(t, map[string]int{"api.invalid:80": 1}, far.dialled())

	app.RequireStop()
}
