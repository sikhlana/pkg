package httpclienttest_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/testing/httpclienttest"
)

// apiClient builds an fx app with the real httpclient and httpnegotiation modules, the client api with a zero Spec,
// the fake's option and opts, starts it, and returns the client.
func apiClient(t *testing.T, f *httpclienttest.Fake, opts ...fx.Option) *http.Client {
	t.Helper()

	var c *http.Client

	app := fxtest.New(t,
		httpclient.Module,
		httpnegotiation.Module,
		httpclient.ProvideClient("api", func() httpclient.Spec { return httpclient.Spec{} }),
		f.Option(),
		fx.Options(opts...),
		fx.Invoke(fx.Annotate(func(cl *http.Client) { c = cl }, fx.ParamTags(httpclient.NameTag("api")))),
	)

	app.RequireStart()
	t.Cleanup(app.RequireStop)

	return c
}

func TestOptionMiddlewareRunsAroundFake(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/users/{id}", httpclienttest.Status(http.StatusOK))

	c := apiClient(t, f,
		httpclient.ProvideMiddleware("api", func() httpclient.Middleware {
			return httpclient.MiddlewareFunc(func(r *http.Request, next http.RoundTripper) (*http.Response, error) {
				r = r.Clone(r.Context())
				r.Header.Set("Authorization", "Bearer token")

				return next.RoundTrip(r)
			})
		}),
	)

	resp, _, err := send(t, c, http.MethodGet, "https://api.test/users/1", nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	records := f.Matched("GET api.test/users/{id}")
	require.Len(t, records, 1)
	assert.Equal(t, "Bearer token", records[0].Header.Get("Authorization"))
}

func TestOptionRetriesReachFake(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/flaky", httpclienttest.Sequence(
		httpclienttest.Status(http.StatusServiceUnavailable),
		httpclienttest.Status(http.StatusOK),
	))

	c := apiClient(t, f, httpclient.ProvideMiddleware("api", resendOn503))

	resp, _, err := send(t, c, http.MethodGet, "https://api.test/flaky", nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Len(t, f.Requests(), 2)
}

func TestOptionInvalidSettingsFail(t *testing.T) {
	f := httpclienttest.New(t)

	app := fx.New(
		fx.NopLogger,
		httpclient.Module,
		httpnegotiation.Module,
		httpclient.ProvideClient("api", func() httpclient.Spec {
			return httpclient.Spec{Timeout: -time.Second}
		}),
		f.Option(),
		fx.Invoke(fx.Annotate(func(*http.Client) {}, fx.ParamTags(httpclient.NameTag("api")))),
	)

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), `building client "api": validating spec`)
	assert.Contains(t, app.Err().Error(), "Settings.Timeout")
}

func TestOptionUsesAppCodecs(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/note", httpclienttest.Value(http.StatusOK, note{Text: "hi"}))

	c := apiClient(t, f)

	resp, body, err := send(t, c, http.MethodGet, "https://api.test/note", nil, "Accept", "application/json")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.JSONEq(t, `{"text":"hi"}`, body)
}

func TestOptionUsesDecoratedCodecGroup(t *testing.T) {
	f := httpclienttest.New(t, httpclienttest.WithCodecs(httpnegotiation.JSON{}))
	f.Handle("GET api.test/note", httpclienttest.Value(http.StatusOK, note{Text: "hi"}))

	c := apiClient(t, f,
		fx.Decorate(fx.Annotate(
			func(cs []httpnegotiation.Codec) []httpnegotiation.Codec {
				return append(cs, testCodec{})
			},
			fx.ParamTags(httpnegotiation.CodecGroup),
			fx.ResultTags(httpnegotiation.CodecGroup),
		)),
	)

	resp, body, err := send(t, c, http.MethodGet, "https://api.test/note", nil)
	require.NoError(t, err)
	assert.Equal(t, testType, resp.Header.Get("Content-Type"), "the test codec at order 0 comes first")
	assert.Equal(t, "note:hi", body)
}

func TestOptionStacksWithAppDecoration(t *testing.T) {
	f := httpclienttest.New(t)
	f.Handle("GET api.test/ping", httpclienttest.Status(http.StatusOK))

	var c *http.Client

	app := fxtest.New(t,
		f.Option(),
		fx.Module("app",
			httpclient.Module,
			httpnegotiation.Module,
			httpclient.ProvideClient("api", func() httpclient.Spec { return httpclient.Spec{} }),
			fx.Decorate(func(p httpclient.Provider) httpclient.Provider {
				return func(spec httpclient.Spec, opts ...httpclient.Option) (*http.Client, error) {
					cl, err := p(spec, opts...)
					if err != nil {
						return nil, err
					}

					cl.Transport = httpclient.Chain(cl.Transport, httpclient.MiddlewareFunc(
						func(r *http.Request, next http.RoundTripper) (*http.Response, error) {
							r = r.Clone(r.Context())
							r.Header.Set("X-App", "decorated")

							return next.RoundTrip(r)
						}))

					return cl, nil
				}
			}),
			fx.Invoke(fx.Annotate(func(cl *http.Client) { c = cl }, fx.ParamTags(httpclient.NameTag("api")))),
		),
	)

	app.RequireStart()
	t.Cleanup(app.RequireStop)

	_, _, err := send(t, c, http.MethodGet, "https://api.test/ping", nil)
	require.NoError(t, err)

	records := f.Requests()
	require.Len(t, records, 1)
	assert.Equal(t, "decorated", records[0].Header.Get("X-App"))
}

func TestTransportWithoutFx(t *testing.T) {
	f := httpclienttest.New(t, httpclienttest.WithCodecs(httpnegotiation.JSON{}))
	f.Handle("GET api.test/note", httpclienttest.Value(http.StatusOK, note{Text: "hi"}))

	c := &http.Client{Transport: f.Transport(http.DefaultTransport)}

	resp, body, err := send(t, c, http.MethodGet, "https://api.test/note", nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.JSONEq(t, `{"text":"hi"}`, body)

	c.CloseIdleConnections()
}
