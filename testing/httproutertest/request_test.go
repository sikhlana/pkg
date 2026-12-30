package httproutertest_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/testing/httproutertest"
)

// inspected sends a request to /inspect and returns what the handler saw of it.
func inspected(t *testing.T, env *httproutertest.Env, body any, opts ...httproutertest.RequestOption) seen {
	t.Helper()

	rec := env.Do(t, http.MethodPost, "/inspect", body, opts...)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var s seen

	env.Decode(t, rec, &s)

	return s
}

func TestDoEncodesAStructBodyAsJSON(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	s := inspected(t, env, site{Domain: "a.test"})

	assert.Equal(t, "application/json; charset=utf-8", s.ContentType)
	assert.JSONEq(t, `{"domain":"a.test"}`, s.Body)
	assert.Equal(t, int64(len(s.Body)), s.ContentLength)
}

func TestDoPicksTheFirstCodecThatCanEncode(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	s := inspected(t, env, note{Text: "hi"})

	assert.Equal(t, testType, s.ContentType, "the test codec comes ahead of JSON")
	assert.Equal(t, "note:hi", s.Body)

	s = inspected(t, env, site{Domain: "a.test"})

	assert.Equal(t, "application/json; charset=utf-8", s.ContentType, "the test codec can't encode a site")
}

func TestDoEncodesUnderTheChosenContentType(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	s := inspected(t, env, note{Text: "hi"}, httproutertest.WithContentType("application/json"))

	assert.Equal(t, "application/json", s.ContentType, "the test's content type wins")
	assert.JSONEq(t, `{"Text":"hi"}`, s.Body)
}

func TestDoSendsARawBodyUnchanged(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	for name, body := range map[string]any{
		"string": `{"domain":`,
		"bytes":  []byte(`{"domain":`),
		"reader": io.MultiReader(strings.NewReader(`{"domain":`)),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := inspected(t, env, body, httproutertest.WithContentType("application/json"))

			assert.Equal(t, "application/json", s.ContentType)
			assert.Equal(t, `{"domain":`, s.Body)
		})
	}

	t.Run("malformed", func(t *testing.T) {
		t.Parallel()

		rec := env.Do(t, http.MethodPost, "/sites", `{"domain":`, httproutertest.WithContentType("application/json"))

		assert.Equal(t, http.StatusBadRequest, env.Problem(t, rec).Status, "the app renders its 400 problem")
	})

	t.Run("reader of unknown length", func(t *testing.T) {
		t.Parallel()

		rec := env.Do(t, http.MethodPost, "/sites", io.MultiReader(strings.NewReader(`{"domain":"a.test"}`)),
			httproutertest.WithContentType("application/json"))

		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	})

	t.Run("no content type", func(t *testing.T) {
		t.Parallel()

		assert.Empty(t, inspected(t, env, "plain").ContentType, "a raw body without one is sent without one")
	})
}

func TestDoSendsNoBodyWithoutContentType(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	s := inspected(t, env, nil)

	assert.Empty(t, s.ContentType)
	assert.Empty(t, s.Accept, "Accept stays unset")
	assert.Empty(t, s.Body)
}

func TestDoFailsOnAnUnencodableBody(t *testing.T) {
	t.Parallel()

	msg := expectFailure(t, func(tb testing.TB) {
		env := httproutertest.NewHandler(tb, inspect,
			httpserver.Module,
			httprouter.Module,
			httpnegotiation.ProvideCodec(func() httpnegotiation.Codec { return testCodec{} }),
		)

		env.Do(tb, http.MethodPost, "/inspect", site{Domain: "a.test"})
	})

	assert.Contains(t, msg, "httproutertest_test.site")
}

func TestDoFailsOnAContentTypeNoCodecCanEncode(t *testing.T) {
	t.Parallel()

	msg := expectFailure(t, func(tb testing.TB) {
		env := httproutertest.New(tb, "api", apiApp(apiConfig{}))

		env.Do(tb, http.MethodPost, "/inspect", site{Domain: "a.test"}, httproutertest.WithContentType(testType))
	})

	assert.Contains(t, msg, "httproutertest_test.site")
	assert.Contains(t, msg, testType)
}

func TestDoUsesTheAppsDecoratedCodecGroup(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}),
		fx.Decorate(fx.Annotate(
			func(cs []httpnegotiation.Codec) []httpnegotiation.Codec {
				return append(cs, httpnegotiation.Ordered(-1, anyCodec{}))
			},
			fx.ParamTags(httpnegotiation.CodecGroup),
			fx.ResultTags(httpnegotiation.CodecGroup),
		)),
	)

	assert.Equal(t, "application/x-any", env.Do(t, http.MethodGet, "/sites", nil).Header().Get("Content-Type"),
		"the router answers through the decorated group")
	assert.Equal(t, "application/x-any", inspected(t, env, site{Domain: "a.test"}).ContentType,
		"Do encodes through the same group")
}

func TestDoFromCleanupIsNotCancelled(t *testing.T) {
	t.Parallel()

	t.Run("harness", func(t *testing.T) {
		t.Parallel()

		env := httproutertest.New(t, "api", apiApp(apiConfig{}))

		t.Cleanup(func() {
			rec := env.Do(t, http.MethodGet, "/context", nil)

			assert.Equal(t, "<nil>", rec.Body.String(), "a request from cleanup arrives live")
		})
	})
}

// TestDoAcceptsResponseControllerCalls checks the calls a streaming or uploading handler makes on its connection work
// as they do on a running server, through the server's telemetry too.
func TestDoAcceptsResponseControllerCalls(t *testing.T) {
	t.Parallel()

	calls := map[string]func(rc *http.ResponseController) error{
		"/flush":          (*http.ResponseController).Flush,
		"/full-duplex":    (*http.ResponseController).EnableFullDuplex,
		"/read-deadline":  func(rc *http.ResponseController) error { return rc.SetReadDeadline(time.Now().Add(time.Hour)) },
		"/write-deadline": func(rc *http.ResponseController) error { return rc.SetWriteDeadline(time.Time{}) },
	}

	handler := func() httprouter.Handler {
		return httprouter.RegisterFunc(func(g *echo.Group) {
			for path, call := range calls {
				g.GET(path, func(c *echo.Context) error {
					if err := call(http.NewResponseController(c.Response())); err != nil {
						return err
					}

					return c.String(http.StatusOK, "done")
				})
			}
		})
	}

	_, tracer := recordingTracer(t)

	for name, opts := range map[string][]fx.Option{
		"plain": {appModules()}, "with telemetry": {appModules(), tracer},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			env := httproutertest.NewHandler(t, handler, opts...)

			for path := range calls {
				rec := env.Do(t, http.MethodGet, path, nil)

				assert.Equal(t, http.StatusOK, rec.Code, "%s: %s", path, rec.Body)
				assert.Equal(t, "done", rec.Body.String(), path)
			}
		})
	}
}

func TestDoServesATLSServerOverTLS(t *testing.T) {
	t.Parallel()

	certURI, keyURI := keyPair(t)

	var cfg apiConfig

	cfg.API.TLS.Enabled = true
	require.NoError(t, cfg.API.TLS.Cert.UnmarshalText([]byte(certURI)))
	require.NoError(t, cfg.API.TLS.Key.UnmarshalText([]byte(keyURI)))

	tlsEnv := httproutertest.New(t, "api", apiApp(cfg))
	plainEnv := httproutertest.New(t, "api", apiApp(apiConfig{}))

	assert.Equal(t, "https", inspected(t, tlsEnv, nil).Scheme, "a TLS server's requests arrive over TLS")
	assert.Equal(t, "http", inspected(t, plainEnv, nil).Scheme)

	t.Run("https target on a plain server", func(t *testing.T) {
		t.Parallel()

		rec := plainEnv.Do(t, http.MethodGet, "https://api.test/inspect", nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var s seen

		plainEnv.Decode(t, rec, &s)
		assert.Equal(t, "http", s.Scheme, "only the server's config decides TLS")
	})

	t.Run("server name follows the host", func(t *testing.T) {
		t.Parallel()

		for host, want := range map[string]string{
			"api.test":        "api.test",
			"api.test:8443":   "api.test",
			"192.0.2.10:8443": "",
			"192.0.2.10":      "",
			"[2001:db8::1]":   "",
		} {
			s := inspected(t, tlsEnv, nil, httproutertest.WithHeader("Host", host))

			assert.Equal(t, want, s.TLSServerName, "host %s: a handshake's server name has no port and no IP", host)
		}
	})
}
