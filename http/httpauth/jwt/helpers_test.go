package jwt_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jws"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpauth"
	"go.saifmahmud.name/pkg/http/httpauth/jwt"
	"go.saifmahmud.name/pkg/http/httpproblem"
)

// principal is the consumer's own type a test's tokens decode into.
type principal struct {
	Subject string `json:"sub"`
}

// fast returns timings with a short backoff and the default refresh intervals and unknown-key window, so nothing but a
// test's own requests fetches a JWKS after its first fetch.
func fast() jwt.Timings {
	t := jwt.DefaultTimings()
	t.MinBackoff = 20 * time.Millisecond
	t.MaxBackoff = 100 * time.Millisecond

	return t
}

// provider is an identity provider serving its JWKS on 127.0.0.1:0, counting its fetches.
type provider struct {
	server *httptest.Server
	url    string

	mu           sync.Mutex
	public       []jwk.Key
	status       int
	cacheControl string
	hold         chan struct{}

	fetches atomic.Int32
}

// newProvider returns a provider serving an empty JWKS, stopped when the test ends.
func newProvider(t *testing.T) *provider {
	t.Helper()

	p := &provider{}
	p.server = httptest.NewServer(http.HandlerFunc(p.serve))
	p.url = p.server.URL + "/.well-known/jwks.json"

	t.Cleanup(p.server.Close)

	return p
}

// newDownProvider returns a provider whose URL refuses connections until up is called.
func newDownProvider(t *testing.T) *provider {
	t.Helper()

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	addr := l.Addr().String()

	require.NoError(t, l.Close())

	return &provider{url: "http://" + addr + "/.well-known/jwks.json"}
}

// up starts serving on a down provider's address.
func (p *provider) up(t *testing.T) {
	t.Helper()

	addr := strings.TrimSuffix(strings.TrimPrefix(p.url, "http://"), "/.well-known/jwks.json")

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", addr)
	require.NoError(t, err)

	p.server = httptest.NewUnstartedServer(http.HandlerFunc(p.serve))
	require.NoError(t, p.server.Listener.Close())
	p.server.Listener = l
	p.server.Start()

	t.Cleanup(p.server.Close)
}

// serve answers a fetch of the JWKS.
func (p *provider) serve(w http.ResponseWriter, _ *http.Request) {
	p.fetches.Add(1)

	p.mu.Lock()
	hold, status, cacheControl := p.hold, p.status, p.cacheControl
	p.mu.Unlock()

	if hold != nil {
		<-hold
	}

	if status != 0 {
		w.WriteHeader(status)

		return
	}

	p.mu.Lock()
	set := jwk.NewSet()

	for _, k := range p.public {
		_ = set.AddKey(k)
	}

	p.mu.Unlock()

	b, _ := json.Marshal(set)

	if cacheControl != "" {
		w.Header().Set("Cache-Control", cacheControl)
	}

	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

// fail makes every fetch answer status, or the JWKS again for 0.
func (p *provider) fail(status int) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.status = status
}

// setCacheControl makes every fetch answer with the Cache-Control header v.
func (p *provider) setCacheControl(v string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.cacheControl = v
}

// holdFetches makes every fetch wait until the returned function is called.
func (p *provider) holdFetches() func() {
	p.mu.Lock()
	defer p.mu.Unlock()

	hold := make(chan struct{})
	p.hold = hold

	return sync.OnceFunc(func() {
		p.mu.Lock()
		p.hold = nil
		p.mu.Unlock()

		close(hold)
	})
}

// publish adds k's public key to the JWKS.
func (p *provider) publish(t *testing.T, k jwk.Key) {
	t.Helper()

	pub, err := k.PublicKey()
	require.NoError(t, err)

	p.mu.Lock()
	defer p.mu.Unlock()

	p.public = append(p.public, pub)
}

// remove takes the key with kid out of the JWKS.
func (p *provider) remove(kid string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	kept := p.public[:0]

	for _, k := range p.public {
		if id, _ := k.KeyID(); id != kid {
			kept = append(kept, k)
		}
	}

	p.public = kept
}

// signer signs tokens with one private key: the key as published, with its kid, and its raw form, which signs
// without jwx setting the kid header from the key.
type signer struct {
	key jwk.Key
	raw any
	alg jwa.SignatureAlgorithm
}

// newKey returns a signer over a new key of alg's type, with kid and, when stateAlg is set, alg stated on the key.
func newKey(t *testing.T, alg jwa.SignatureAlgorithm, kid string, stateAlg bool) signer {
	t.Helper()

	var raw any

	switch alg {
	case jwa.RS256():
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		require.NoError(t, err)

		raw = k
	default:
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)

		raw = k
	}

	key, err := jwk.Import(raw)
	require.NoError(t, err)
	require.NoError(t, key.Set(jwk.KeyIDKey, kid))

	if stateAlg {
		require.NoError(t, key.Set(jwk.AlgorithmKey, alg))
	}

	return signer{key: key, raw: raw, alg: alg}
}

// sign returns claims signed by s, with s's kid in the header.
func (s signer) sign(t *testing.T, claims map[string]any) string {
	t.Helper()

	kid, _ := s.key.KeyID()

	return s.signWithKeyID(t, claims, kid)
}

// signWithKeyID returns claims signed by s, naming kid in the header, or no kid when it's empty.
func (s signer) signWithKeyID(t *testing.T, claims map[string]any, kid string) string {
	t.Helper()

	payload, err := json.Marshal(claims)
	require.NoError(t, err)

	headers := jws.NewHeaders()

	if kid != "" {
		require.NoError(t, headers.Set(jws.KeyIDKey, kid))
	}

	signed, err := jws.Sign(payload, jws.WithKey(s.alg, s.raw, jws.WithProtectedHeaders(headers)))
	require.NoError(t, err)

	return string(signed)
}

// claims returns the claims of a token from iss for aud, expiring at exp from now, for the subject user-42.
func claims(iss, aud string, exp time.Duration) map[string]any {
	return map[string]any{
		"iss": iss,
		"aud": aud,
		"sub": "user-42",
		"exp": time.Now().Add(exp).Unix(),
	}
}

// app is what a test builds verifiers in: the lifecycle that starts them and their log.
type app struct {
	lc        *fxtest.Lifecycle
	verifiers *jwt.Verifiers
	logs      *logs
}

// newApp returns verifiers over issuers, each declared with no leeway, fetching through client when it isn't nil,
// that haven't started.
func newApp(t *testing.T, issuers map[string]jwt.IssuerConfig, ti jwt.Timings, client *http.Client) *app {
	t.Helper()

	declared := make(map[string]jwt.IssuerSettings, len(issuers))

	for name := range issuers {
		declared[name] = jwt.IssuerSettings{}
	}

	return newDeclaredApp(t, issuers, declared, ti, client)
}

// newDeclaredApp returns verifiers over issuers and the issuers declared, fetching through client when it isn't nil,
// that haven't started.
func newDeclaredApp(
	t *testing.T,
	issuers map[string]jwt.IssuerConfig,
	declared map[string]jwt.IssuerSettings,
	ti jwt.Timings,
	client *http.Client,
) *app {
	t.Helper()

	a := &app{lc: fxtest.NewLifecycle(t), logs: &logs{}}
	a.verifiers = jwt.NewWithTimings(jwt.Params{
		Lifecycle:  a.lc,
		Config:     jwt.Config{Issuers: issuers},
		Declared:   declared,
		Logger:     a.logs.logger(),
		HTTPClient: client,
	}, ti)

	return a
}

// verifier returns the verifier of name, requiring it.
func (a *app) verifier(t *testing.T, name string) *jwt.Verifier {
	t.Helper()

	v, err := a.verifiers.Verifier(name)
	require.NoError(t, err)

	return v
}

// start starts the app, stopping it when the test ends.
func (a *app) start(t *testing.T) {
	t.Helper()

	a.lc.RequireStart()
	t.Cleanup(a.lc.RequireStop)
}

// ready waits until the verifiers are ready.
func (a *app) ready(t *testing.T) {
	t.Helper()

	require.Eventually(t, func() bool { return a.verifiers.Ready(t.Context()) == nil }, 5*time.Second,
		5*time.Millisecond)
}

// issuer returns the config of an issuer at p, with iss and the audience sites-api.
func issuer(p *provider, iss string) jwt.IssuerConfig {
	return jwt.IssuerConfig{JWKSURL: p.url, Issuer: iss, Audiences: []string{"sites-api"}}
}

// server is an Echo instance rendering errors as httpproblem does, with one route behind middleware, recording the
// principal its handler read from the request's context.
type server struct {
	echo    *echo.Echo
	handled atomic.Int32
	seen    atomic.Pointer[principal]
}

// newServer returns a server whose GET / runs behind mw.
func newServer(mw ...echo.MiddlewareFunc) *server {
	s := &server{echo: echo.New()}
	problems := httpproblem.NewWriter()

	s.echo.HTTPErrorHandler = func(c *echo.Context, err error) {
		problems.WriteError(c.Response(), c.Request(), err)
	}

	s.echo.GET("/", func(c *echo.Context) error {
		s.handled.Add(1)

		if p, ok := httpauth.FromContext[principal](c.Request().Context()); ok {
			s.seen.Store(&p)
		}

		return c.NoContent(http.StatusNoContent)
	}, mw...)

	return s
}

// get sends GET / with token as its bearer token.
func (s *server) get(t *testing.T, token string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	req.Header.Set(echo.HeaderAuthorization, "Bearer "+token)

	rec := httptest.NewRecorder()

	s.echo.ServeHTTP(rec, req)

	return rec
}

// retryAfter returns rec's Retry-After in seconds, requiring a whole number.
func retryAfter(t *testing.T, rec *httptest.ResponseRecorder) int {
	t.Helper()

	n, err := strconv.Atoi(rec.Header().Get("Retry-After"))
	require.NoError(t, err, "Retry-After %q", rec.Header().Get("Retry-After"))

	return n
}

// counting is an HTTP transport counting the requests it sends.
type counting struct {
	requests atomic.Int32
}

// RoundTrip counts req and sends it.
func (c *counting) RoundTrip(req *http.Request) (*http.Response, error) {
	c.requests.Add(1)

	return http.DefaultTransport.RoundTrip(req)
}

// logs is a logger's output, safe for concurrent use.
type logs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends p.
func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.buf.Write(p)
}

// count returns how many records hold every one of parts.
func (l *logs) count(parts ...string) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	n := 0

	for line := range strings.SplitSeq(l.buf.String(), "\n") {
		matched := line != ""

		for _, part := range parts {
			matched = matched && strings.Contains(line, part)
		}

		if matched {
			n++
		}
	}

	return n
}

// String returns what was written so far.
func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.buf.String()
}

// configKeys returns every key t's fields decode from, as configvalidator names them, beneath prefix, with * for a map
// entry's name.
func configKeys(t reflect.Type, prefix string) []string {
	var keys []string

	for f := range t.Fields() {
		segment, ok := configvalidator.KeySegment(f)

		if !ok {
			continue
		}

		key := prefix

		if segment != "" {
			key = strings.TrimPrefix(prefix+"."+segment, ".")
		}

		keys = append(keys, valueKeys(f.Type, key)...)
	}

	return keys
}

// valueKeys returns the keys a value of type t at key decodes from: key itself for a single value, and the keys
// beneath it for a struct or a map's entries.
func valueKeys(t reflect.Type, key string) []string {
	switch {
	case configvalidator.DecodesText(t):
		return []string{key}
	case t.Kind() == reflect.Struct:
		return configKeys(t, key)
	case t.Kind() == reflect.Map:
		return valueKeys(t.Elem(), key+".*")
	default:
		return []string{key}
	}
}

// logger returns a text logger writing to l at every level.
func (l *logs) logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug}))
}
