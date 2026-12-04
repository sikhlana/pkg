package httprestclient_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/typepb"
	"google.golang.org/protobuf/types/known/wrapperspb"
	"resty.dev/v3"

	"github.com/sikhlana/pkg/http/httpclient"
	"github.com/sikhlana/pkg/http/httpnegotiation"
	"github.com/sikhlana/pkg/http/httpnegotiation/protobuf"
	"github.com/sikhlana/pkg/http/httprestclient"
)

// named is a protobuf message whose JSON goes through its own methods, as a message generated with a JSON plugin
// does.
type named struct {
	wrapperspb.StringValue
}

func (n *named) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]string{"named": n.GetValue()})
}

func (n *named) UnmarshalJSON(b []byte) error {
	var v map[string]string

	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}

	n.Value = v["named"]

	return nil
}

// field returns a generated proto message without JSON methods, with a snake_case field.
func field() *typepb.Field {
	return &typepb.Field{Name: "id", TypeUrl: "t1"}
}

// withCore lists httpnegotiation.Module.
func withCore() []fx.Option {
	return []fx.Option{httpnegotiation.Module}
}

// withProtobuf lists httpnegotiation.Module and protobuf.Module.
func withProtobuf() []fx.Option {
	return []fx.Option{httpnegotiation.Module, protobuf.Module}
}

// allCodecs returns the codecs httpnegotiation.Module and protobuf.Module plug in.
func allCodecs() []httpnegotiation.Codec {
	return []httpnegotiation.Codec{
		httpnegotiation.JSON{}, httpnegotiation.Text{}, protobuf.Codec{}, protobuf.JSONCodec{},
	}
}

// plainName is a result or body that isn't a protobuf message.
type plainName struct {
	Name string `json:"name"`
}

// echoServer is a backend answering every request with its content type and body, recording the last request's
// headers and body.
type echoServer struct {
	srv         *httptest.Server
	status      int
	contentType string
	body        []byte

	mu     sync.Mutex
	header http.Header
	got    []byte
}

// newEchoServer starts an echoServer on 127.0.0.1:0 answering status, contentType and body, and closes it at the end
// of the test.
func newEchoServer(t *testing.T, status int, contentType string, body []byte) *echoServer {
	t.Helper()

	s := &echoServer{status: status, contentType: contentType, body: body}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ := io.ReadAll(r.Body)

		s.mu.Lock()
		s.header, s.got = r.Header.Clone(), got
		s.mu.Unlock()

		w.Header().Set("Content-Type", s.contentType)
		w.WriteHeader(s.status)
		_, _ = w.Write(s.body)
	}))
	t.Cleanup(s.srv.Close)

	return s
}

// last returns the last request's headers and body.
func (s *echoServer) last() (http.Header, []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.header, s.got
}

// marshal returns m's protobuf encoding.
func marshal(t *testing.T, m proto.Message) []byte {
	t.Helper()

	b, err := proto.Marshal(m)
	require.NoError(t, err)

	return b
}

// standalone builds a REST client for baseURL without fx, with codecs.
func standalone(t *testing.T, baseURL string, codecs ...httpnegotiation.Codec) *resty.Client {
	t.Helper()

	cfg := httprestclient.Config{BaseURL: baseURL}

	c, err := httprestclient.NewProvider(httprestclient.ProviderParams{Codecs: codecs})(cfg, wrapped(t, cfg))
	require.NoError(t, err)

	return c
}

// wired starts an app with httpclient.Module, Module and opts declaring the REST client billing for baseURL, and
// returns it.
func wired(t *testing.T, baseURL string, opts ...fx.Option) *resty.Client {
	t.Helper()

	var got clients

	app := fxtest.New(t, append(opts,
		httpclient.Module,
		httprestclient.Module,
		httprestclient.ProvideClient("billing", func() httprestclient.Config {
			return httprestclient.Config{BaseURL: baseURL}
		}),
		fx.Invoke(func(c clients) { got = c }),
	)...)

	app.RequireStart()
	t.Cleanup(app.RequireStop)

	return got.Billing
}

func TestNegotiationProtobufResponse(t *testing.T) {
	s := newEchoServer(t, http.StatusOK, "application/x-protobuf", marshal(t, wrapperspb.String("a")))
	c := wired(t, s.srv.URL, withProtobuf()...)

	var got wrapperspb.StringValue

	res, err := c.R().SetContext(t.Context()).SetResult(&got).Get("/names/1")

	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, res.StatusCode())
	assert.Equal(t, "a", got.GetValue())

	header, _ := s.last()
	assert.Equal(t, "application/x-protobuf, application/json;q=0.9", header.Get("Accept"))
}

func TestNegotiationJSONIntoPlainProtoMessage(t *testing.T) {
	for _, contentType := range []string{"application/json", "application/json; charset=utf-8"} {
		t.Run(contentType, func(t *testing.T) {
			s := newEchoServer(t, http.StatusOK, contentType, []byte(`{"typeUrl":"t1"}`))
			c := wired(t, s.srv.URL, withProtobuf()...)

			var got typepb.Field

			_, err := c.R().SetContext(t.Context()).SetResult(&got).Get("/")

			require.NoError(t, err)
			assert.Equal(t, "t1", got.GetTypeUrl())
		})
	}
}

func TestNegotiationProblemResponse(t *testing.T) {
	s := newEchoServer(t, http.StatusNotFound, "application/problem+json", []byte(`{"title":"Not Found","status":404}`))
	c := wired(t, s.srv.URL, withProtobuf()...)

	var problem struct {
		Title  string `json:"title"`
		Status int    `json:"status"`
	}

	res, err := c.R().
		SetContext(t.Context()).
		SetResult(&wrapperspb.StringValue{}).
		SetResultError(&problem).
		Get("/names/1")

	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, res.StatusCode())
	assert.Equal(t, "Not Found", problem.Title)
	assert.Equal(t, http.StatusNotFound, problem.Status)
}

func TestNegotiationAccept(t *testing.T) {
	for name, tt := range map[string]struct {
		opts     []fx.Option
		result   any
		accept   string
		download bool
		want     []string
	}{
		"protobuf result": {
			opts: withProtobuf(), result: &typepb.Field{},
			want: []string{"application/x-protobuf, application/json;q=0.9"},
		},
		"plain result":      {opts: withProtobuf(), result: &plainName{}, want: []string{"application/json"}},
		"no result":         {opts: withProtobuf()},
		"download":          {opts: withProtobuf(), download: true},
		"without protobuf":  {opts: withCore(), result: &typepb.Field{}, want: []string{"application/json"}},
		"without codecs":    {result: &plainName{}},
		"set by the caller": {opts: withProtobuf(), result: &typepb.Field{}, accept: "text/csv", want: []string{"text/csv"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newEchoServer(t, http.StatusOK, "application/json", []byte(`{}`))
			c := wired(t, s.srv.URL, tt.opts...)
			r := c.R().SetContext(t.Context())

			if tt.result != nil {
				r.SetResult(tt.result)
			}

			if tt.accept != "" {
				r.SetHeader("Accept", tt.accept)
			}

			if tt.download {
				r.SetResponseDoNotParse(true)
			}

			res, err := r.Get("/")
			require.NoError(t, err)

			if tt.download {
				require.NoError(t, res.Body.Close())
			}

			header, _ := s.last()
			assert.Equal(t, tt.want, header.Values("Accept"))
		})
	}
}

func TestNegotiationAcceptSetOnTheClient(t *testing.T) {
	s := newEchoServer(t, http.StatusOK, "application/json", []byte(`{}`))
	c := wired(t, s.srv.URL, withProtobuf()...)
	c.SetHeader("Accept", "application/json")

	_, err := c.R().SetContext(t.Context()).SetResult(&typepb.Field{}).Get("/")
	require.NoError(t, err)

	header, _ := s.last()
	assert.Equal(t, "application/json", header.Get("Accept"))
}

func TestNegotiationJSONWithoutProtobuf(t *testing.T) {
	s := newEchoServer(t, http.StatusOK, "application/json", []byte(`{"named":"a"}`))
	c := wired(t, s.srv.URL, withCore()...)

	var got named

	_, err := c.R().SetContext(t.Context()).SetResult(&got).Get("/")

	require.NoError(t, err)
	assert.Equal(t, "a", got.GetValue())

	header, _ := s.last()
	assert.Equal(t, "application/json", header.Get("Accept"))
}

func TestNegotiationWithoutCoreModule(t *testing.T) {
	s := newEchoServer(t, http.StatusOK, "application/json", []byte(`{"name":"a"}`))
	c := wired(t, s.srv.URL)

	var got plainName

	_, err := c.R().SetContext(t.Context()).SetResult(&got).Get("/")

	require.NoError(t, err)
	assert.Equal(t, "a", got.Name)
	assert.NotContains(t, c.ContentTypeDecoders(), "application/json", "JSON stays resty's own")
	assert.NotContains(t, c.ContentTypeEncoders(), "application/json", "JSON stays resty's own")

	withCodecs := wired(t, s.srv.URL, withCore()...)

	assert.Contains(t, withCodecs.ContentTypeDecoders(), "application/json")
}

func TestNegotiationContentType(t *testing.T) {
	t.Run("protobuf body", func(t *testing.T) {
		s := newEchoServer(t, http.StatusOK, "application/json", []byte(`{}`))
		c := wired(t, s.srv.URL, withProtobuf()...)

		_, err := c.R().SetContext(t.Context()).SetBody(wrapperspb.String("a")).Post("/")
		require.NoError(t, err)

		header, body := s.last()
		assert.Equal(t, "application/x-protobuf", header.Get("Content-Type"))
		assert.Equal(t, marshal(t, wrapperspb.String("a")), body)
	})

	t.Run("set by the caller", func(t *testing.T) {
		s := newEchoServer(t, http.StatusOK, "application/json", []byte(`{}`))
		c := wired(t, s.srv.URL, withProtobuf()...)

		_, err := c.R().SetContext(t.Context()).SetHeader("Content-Type", "application/json").SetBody(field()).Post("/")
		require.NoError(t, err)

		header, got := s.last()
		assert.Equal(t, "application/json", header.Get("Content-Type"))
		assert.JSONEq(t, `{"name":"id","typeUrl":"t1"}`, string(got))
	})

	t.Run("own JSON methods", func(t *testing.T) {
		s := newEchoServer(t, http.StatusOK, "application/json", []byte(`{}`))
		c := wired(t, s.srv.URL, withProtobuf()...)

		body := &named{}
		body.Value = "a"

		_, err := c.R().SetContext(t.Context()).SetHeader("Content-Type", "application/json").SetBody(body).Post("/")
		require.NoError(t, err)

		_, got := s.last()
		assert.JSONEq(t, `{"named":"a"}`, string(got))
	})

	t.Run("plain body", func(t *testing.T) {
		s := newEchoServer(t, http.StatusOK, "application/json", []byte(`{}`))
		c := wired(t, s.srv.URL, withCore()...)

		_, err := c.R().SetContext(t.Context()).SetBody(plainName{Name: "a"}).Post("/")
		require.NoError(t, err)

		header, got := s.last()
		assert.Equal(t, "application/json; charset=utf-8", header.Get("Content-Type"))
		assert.JSONEq(t, `{"name":"a"}`, string(got))
	})

	t.Run("byte-slice body", func(t *testing.T) {
		png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
		s := newEchoServer(t, http.StatusOK, "application/json", []byte(`{}`))
		c := wired(t, s.srv.URL, withCore()...)

		_, err := c.R().SetContext(t.Context()).SetBody(png).Post("/")
		require.NoError(t, err)

		header, got := s.last()
		assert.Equal(t, "image/png", header.Get("Content-Type"))
		assert.Equal(t, png, got)
	})

	t.Run("string body", func(t *testing.T) {
		s := newEchoServer(t, http.StatusOK, "application/json", []byte(`{}`))
		c := wired(t, s.srv.URL, withCore()...)

		_, err := c.R().SetContext(t.Context()).SetBody("hello").Post("/")
		require.NoError(t, err)

		header, got := s.last()
		assert.Equal(t, "text/plain; charset=utf-8", header.Get("Content-Type"))
		assert.Equal(t, "hello", string(got))
	})
}

func TestNegotiationStandalone(t *testing.T) {
	s := newEchoServer(t, http.StatusOK, "application/x-protobuf", marshal(t, wrapperspb.String("a")))
	c := standalone(t, s.srv.URL, allCodecs()...)

	var got wrapperspb.StringValue

	_, err := c.R().SetContext(t.Context()).SetResult(&got).Get("/")

	require.NoError(t, err)
	assert.Equal(t, "a", got.GetValue())

	header, _ := s.last()
	assert.Equal(t, "application/x-protobuf, application/json;q=0.9", header.Get("Accept"))
}

func TestNegotiationStandaloneWithoutCodecs(t *testing.T) {
	s := newEchoServer(t, http.StatusOK, "application/json", []byte(`{"name":"a"}`))
	c := standalone(t, s.srv.URL)

	var got plainName

	_, err := c.R().SetContext(t.Context()).SetResult(&got).Get("/")

	require.NoError(t, err)
	assert.Equal(t, "a", got.Name)

	header, _ := s.last()
	assert.Empty(t, header.Values("Accept"))
}

func TestNegotiationDuplicateCodec(t *testing.T) {
	for name, codecs := range map[string][]httpnegotiation.Codec{
		"protobuf twice": {protobuf.Codec{}, protobuf.Codec{}},
		"JSON at one order": {
			httpnegotiation.JSON{},
			httpnegotiation.Ordered(100, protobuf.JSONCodec{}),
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := httprestclient.Config{BaseURL: "https://api.test"}

			_, err := httprestclient.NewProvider(httprestclient.ProviderParams{Codecs: codecs})(cfg, wrapped(t, cfg))

			require.ErrorIs(t, err, httpnegotiation.ErrDuplicateMediaType)
		})
	}
}

// exchange adapts a net/http handler's arguments to an httpnegotiation.Exchange.
type exchange struct {
	w http.ResponseWriter
	r *http.Request
}

func (x exchange) Request() *http.Request {
	return x.r
}

func (x exchange) Response() http.ResponseWriter {
	return x.w
}

func TestNegotiationRoundTrip(t *testing.T) {
	n, newErr := httpnegotiation.NewNegotiator(allCodecs()...)
	require.NoError(t, newErr)

	// The server binds and answers through the same negotiator httprouter builds from the app's codecs.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in wrapperspb.StringValue

		if _, bindErr := n.Bind(r, &in); bindErr != nil {
			http.Error(w, bindErr.Error(), http.StatusBadRequest)

			return
		}

		r = r.WithContext(httpnegotiation.NewContext(r.Context(), n))

		if respondErr := httpnegotiation.Respond(
			exchange{w: w, r: r},
			http.StatusCreated,
			wrapperspb.String(in.GetValue()+"!"),
		); respondErr != nil {
			http.Error(w, respondErr.Error(), http.StatusNotAcceptable)
		}
	}))
	t.Cleanup(srv.Close)

	for name, c := range map[string]*resty.Client{
		"with fx":    wired(t, srv.URL, withProtobuf()...),
		"standalone": standalone(t, srv.URL, allCodecs()...),
	} {
		t.Run(name, func(t *testing.T) {
			var got wrapperspb.StringValue

			res, err := c.R().SetContext(t.Context()).SetBody(wrapperspb.String("a")).SetResult(&got).Post("/names")

			require.NoError(t, err)
			assert.Equal(t, http.StatusCreated, res.StatusCode())
			assert.Equal(t, "application/x-protobuf", res.Header().Get("Content-Type"))
			assert.Equal(t, "a!", got.GetValue())
		})
	}
}
