package httprouter_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httpnegotiation/protobuf"
	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/kernelrun"
)

// order is a plain bind target with a path, a query, a JSON, an XML and a form field.
type order struct {
	ID    string `json:"id"    param:"id"`
	Lang  string `json:"lang"             query:"lang"`
	Name  string `json:"name"                          form:"name"  xml:"name"`
	Email string `json:"email"                         form:"email"`
}

// upload is a bind target taking a text body.
type upload struct {
	ID  string `param:"id"`
	CSV string `           body:""`
}

// binding is a Handler serving method path that binds into a T and answers it through httpnegotiation.Respond.
func binding[T any](method, path string) route {
	return route{method: method, path: path, h: func(c *echo.Context) error {
		var target T

		if err := c.Bind(&target); err != nil {
			return err
		}

		return httpnegotiation.Respond(c, http.StatusOK, &target)
	}}
}

// answering is a Handler serving GET path that answers v through httpnegotiation.Respond.
func answering(path string, v any) route {
	return route{method: http.MethodGet, path: path, h: func(c *echo.Context) error {
		return httpnegotiation.Respond(c, http.StatusOK, v)
	}}
}

// core returns the codecs httpnegotiation.Module plugs in.
func core() []httpnegotiation.Codec {
	return []httpnegotiation.Codec{httpnegotiation.JSON{}, httpnegotiation.Text{}}
}

// withProtobuf returns the codecs httpnegotiation.Module and protobuf.Module plug in.
func withProtobuf() []httpnegotiation.Codec {
	return append(core(), protobuf.Codec{}, protobuf.JSONCodec{})
}

// negotiating builds a router for handlers through a Provider with codecs.
func negotiating(t *testing.T, codecs []httpnegotiation.Codec, handlers ...httprouter.Handler) *echo.Echo {
	t.Helper()

	e, err := httprouter.NewProvider(httprouter.ProviderParams{Codecs: codecs})(plain(), handlers)
	require.NoError(t, err)

	return e
}

// send serves a request for method and target with body, Content-Type contentType and Accept accept, each when
// non-empty, with e.
func send(t *testing.T, e http.Handler, method, target, contentType, accept, body string) *httptest.ResponseRecorder {
	t.Helper()

	req := request(t, method, target, body)

	if contentType != "" {
		req.Header.Set(echo.HeaderContentType, contentType)
	}

	if accept != "" {
		req.Header.Set(echo.HeaderAccept, accept)
	}

	return do(e, req)
}

// decodeJSON requires body to decode as JSON into a T.
func decodeJSON[T any](t *testing.T, body []byte) T {
	t.Helper()

	var v T

	require.NoError(t, json.Unmarshal(body, &v))

	return v
}

// marshal returns m's protobuf encoding.
func marshal(t *testing.T, m proto.Message) string {
	t.Helper()

	b, err := proto.Marshal(m)
	require.NoError(t, err)

	return string(b)
}

func TestBindProtobufBody(t *testing.T) {
	e := negotiating(t, withProtobuf(), binding[wrapperspb.StringValue](http.MethodPost, "/names"))

	w := send(
		t,
		e,
		http.MethodPost,
		"/names",
		"application/x-protobuf",
		"application/x-protobuf",
		marshal(t, wrapperspb.String("a")),
	)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "application/x-protobuf", w.Header().Get(echo.HeaderContentType))

	var got wrapperspb.StringValue

	require.NoError(t, proto.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, "a", got.GetValue())
}

func TestBindPathValuesBesideClaimedBody(t *testing.T) {
	e := negotiating(t, core(), binding[order](http.MethodPut, "/orders/:id"))

	w := send(t, e, http.MethodPut, "/orders/7", "application/json; charset=utf-8", "", `{"name":"a"}`)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, order{ID: "7", Name: "a"}, decodeJSON[order](t, w.Body.Bytes()))
}

func TestBindQueryValuesOnClaimedBody(t *testing.T) {
	for method, lang := range map[string]string{
		http.MethodPost:   "",
		http.MethodPut:    "",
		http.MethodPatch:  "",
		http.MethodGet:    "en",
		http.MethodDelete: "en",
		echo.QUERY:        "en",
	} {
		t.Run(method, func(t *testing.T) {
			e := negotiating(t, core(), binding[order](method, "/orders"))

			w := send(t, e, method, "/orders?lang=en", "application/json", "", `{}`)

			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, lang, decodeJSON[order](t, w.Body.Bytes()).Lang)
		})
	}
}

// flags is a map of a type of its own, whose elements can't hold a path or query value.
type flags map[string]bool

func TestBindClaimedBodyIntoAMap(t *testing.T) {
	const path = "/tenants/:id/flags"

	for name, tt := range map[string]struct {
		handler route
		target  string
		body    string
		want    string
	}{
		"bools, beside a path value": {
			binding[map[string]bool](http.MethodPut, path), "/tenants/7/flags", `{"beta":true}`, `{"beta":true}`,
		},
		"ints, beside a path value": {
			binding[map[string]int](http.MethodPut, path), "/tenants/7/flags", `{"seats":3}`, `{"seats":3}`,
		},
		"a map type, beside a path value": {
			binding[flags](http.MethodPut, path), "/tenants/7/flags", `{"beta":true}`, `{"beta":true}`,
		},
		"bools, beside a query value on a DELETE": {
			binding[map[string]bool](http.MethodDelete, "/flags"), "/flags?dry=1", `{"beta":true}`, `{"beta":true}`,
		},
		"bools, beside a query value on a QUERY": {
			binding[map[string]bool](echo.QUERY, "/flags"), "/flags?dry=1", `{"beta":true}`, `{"beta":true}`,
		},
		"strings, which take the path value": {
			binding[map[string]string](http.MethodPut, path), "/tenants/7/flags", `{"a":"b"}`, `{"a":"b","id":"7"}`,
		},
		"lists of strings, which take the path value": {
			binding[map[string][]string](http.MethodPut, path), "/tenants/7/flags", `{"a":["b"]}`, `{"a":["b"],"id":["7"]}`,
		},
		"anything, which takes the path and query values": {
			binding[map[string]any](http.MethodDelete, path), "/tenants/7/flags?dry=1", `{"a":1}`, `{"a":1,"dry":"1","id":"7"}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := send(
				t,
				negotiating(t, core(), tt.handler),
				tt.handler.method,
				tt.target,
				"application/json",
				"",
				tt.body,
			)

			require.Equal(t, http.StatusOK, w.Code, w.Body)
			assert.JSONEq(t, tt.want, w.Body.String())
		})
	}
}

func TestBindTextBodyField(t *testing.T) {
	e := negotiating(t, core(), binding[upload](http.MethodPost, "/uploads/:id"))

	w := send(t, e, http.MethodPost, "/uploads/7", "text/csv", "", "a,b")

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, upload{ID: "7", CSV: "a,b"}, decodeJSON[upload](t, w.Body.Bytes()))
}

func TestBindApplicationXML(t *testing.T) {
	e := negotiating(t, core(), binding[order](http.MethodPost, "/orders"))

	w := send(t, e, http.MethodPost, "/orders", "application/xml", "", "<order><name>a</name></order>")

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "a", decodeJSON[order](t, w.Body.Bytes()).Name)
}

func TestBindTextWithoutBodyField(t *testing.T) {
	for contentType, body := range map[string]string{
		"text/plain": "hi",
		"text/xml":   "<order><name>a</name></order>",
	} {
		t.Run(contentType, func(t *testing.T) {
			e := negotiating(t, core(), binding[order](http.MethodPost, "/orders"))

			w := send(t, e, http.MethodPost, "/orders", contentType, "", body)

			assert.Equal(t, "unsupported_media_type", requireProblem(t, w, http.StatusUnsupportedMediaType).Code)
		})
	}
}

func TestBindJSONWithoutCoreModule(t *testing.T) {
	e := router(t, plain(), route{method: http.MethodPost, path: "/orders", h: func(c *echo.Context) error {
		var target order

		if err := c.Bind(&target); err != nil {
			return err
		}

		return c.String(http.StatusOK, target.Name)
	}})

	w := send(t, e, http.MethodPost, "/orders", "application/json", "", `{"name":"a"}`)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "a", w.Body.String())
}

func TestBindFormBody(t *testing.T) {
	e := negotiating(t, core(), binding[order](http.MethodPost, "/signup"))

	w := send(t, e, http.MethodPost, "/signup", "application/x-www-form-urlencoded", "", "email=a%40b.c")

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "a@b.c", decodeJSON[order](t, w.Body.Bytes()).Email)
}

func TestBindMultipartBody(t *testing.T) {
	var buf bytes.Buffer

	mw := multipart.NewWriter(&buf)

	require.NoError(t, mw.WriteField("name", "a"))

	fw, createErr := mw.CreateFormFile("avatar", "avatar.png")
	require.NoError(t, createErr)

	_, writeErr := fw.Write([]byte("png"))
	require.NoError(t, writeErr)
	require.NoError(t, mw.Close())

	e := negotiating(t, core(), route{method: http.MethodPost, path: "/profile", h: func(c *echo.Context) error {
		var target order

		if bindErr := c.Bind(&target); bindErr != nil {
			return bindErr
		}

		fh, err := c.FormFile("avatar")
		if err != nil {
			return err
		}

		f, err := fh.Open()
		if err != nil {
			return err
		}

		defer f.Close()

		avatar, err := io.ReadAll(f)
		if err != nil {
			return err
		}

		return c.String(http.StatusOK, target.Name+":"+string(avatar))
	}})

	w := send(t, e, http.MethodPost, "/profile", mw.FormDataContentType(), "", buf.String())

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "a:png", w.Body.String())
}

func TestBindFailuresRenderAsProblems(t *testing.T) {
	for name, tt := range map[string]struct {
		contentType string
		body        string
		status      int
		code        string
	}{
		"malformed JSON": {
			contentType: "application/json", body: `{"name":`,
			status: http.StatusBadRequest, code: "malformed_body",
		},
		"protobuf into a plain struct": {
			contentType: "application/x-protobuf", body: "\x0a\x01a",
			status: http.StatusUnsupportedMediaType, code: "unsupported_media_type",
		},
		"plain text without a body field": {
			contentType: "text/plain", body: "hi",
			status: http.StatusUnsupportedMediaType, code: "unsupported_media_type",
		},
	} {
		t.Run(name, func(t *testing.T) {
			resp := call(
				t,
				http.MethodPost,
				"/bind",
				tt.body,
				http.Header{echo.HeaderContentType: {tt.contentType}},
				httpnegotiation.Module,
				protobuf.Module,
				httprouter.ProvideServer(
					"api",
					plain,
					func() route { return binding[order](http.MethodPost, "/bind") },
				),
			)

			require.Equal(t, tt.status, resp.Status)
			assert.Equal(t, echo.MIMEApplicationProblemJSON, resp.Header.Get(echo.HeaderContentType))

			p := decodeJSON[problem](t, []byte(resp.Body))

			assert.Equal(t, tt.status, p.Status)
			assert.Equal(t, tt.code, p.Code)
			assert.Empty(t, p.Detail, "the decoder's message never reaches the problem")
			assert.NotContains(t, resp.Body, "unexpected EOF")
		})
	}
}

func TestBindProtobufIntoPlainStructListsSupported(t *testing.T) {
	e := negotiating(t, withProtobuf(), binding[order](http.MethodPost, "/bind"))

	w := send(t, e, http.MethodPost, "/bind", "application/x-protobuf", "", "\x0a\x01a")

	requireProblem(t, w, http.StatusUnsupportedMediaType)

	body := decodeJSON[map[string]any](t, w.Body.Bytes())

	assert.Equal(t, []any{"application/json"}, body["supported"])
}

func TestRespondNotAcceptableRendersAsProblem(t *testing.T) {
	resp := call(t, http.MethodGet, "/order", "", http.Header{echo.HeaderAccept: {"application/xml"}},
		httpnegotiation.Module,
		httprouter.ProvideServer("api", plain, func() route { return answering("/order", order{Name: "a"}) }),
	)

	require.Equal(t, http.StatusNotAcceptable, resp.Status)
	assert.Equal(t, echo.MIMEApplicationProblemJSON, resp.Header.Get(echo.HeaderContentType))

	p := decodeJSON[problem](t, []byte(resp.Body))

	assert.Equal(t, http.StatusNotAcceptable, p.Status)
	assert.Equal(t, "not_acceptable", p.Code)
}

func TestRespondProtobufOnEveryServer(t *testing.T) {
	var api, admin response

	probe := kernelrun.ProvideRunner("probe", func(s servers) kernelrun.Func {
		return func(ctx context.Context) error {
			header := http.Header{echo.HeaderAccept: {"application/x-protobuf"}}

			var err error

			if api, err = fetch(ctx, s.API, http.MethodGet, "/name", "", header); err != nil {
				return err
			}

			admin, err = fetch(ctx, s.Admin, http.MethodGet, "/name", "", header)

			return err
		}
	})

	name := func() route { return answering("/name", wrapperspb.String("a")) }

	require.NoError(t, kernelrun.Run(t.Context(), kernelrun.Options{StopTimeout: 5 * time.Second},
		modules(),
		httpnegotiation.Module,
		protobuf.Module,
		httprouter.ProvideServer("api", plain, name),
		httprouter.ProvideServer("admin", plain, name),
		httpserver.ProvideRunner("api"),
		httpserver.ProvideRunner("admin"),
		probe,
	))

	for server, resp := range map[string]response{"api": api, "admin": admin} {
		assert.Equal(t, http.StatusOK, resp.Status, server)
		assert.Equal(t, "application/x-protobuf", resp.Header.Get(echo.HeaderContentType), server)
		assert.Equal(t, marshal(t, wrapperspb.String("a")), resp.Body, server)
	}
}

func TestRespondWithoutCodecs(t *testing.T) {
	e := router(t, plain(), answering("/name", wrapperspb.String("a")))

	for _, accept := range []string{"application/json", ""} {
		t.Run(accept, func(t *testing.T) {
			requireProblem(t, send(t, e, http.MethodGet, "/name", "", accept, ""), http.StatusInternalServerError)
		})
	}
}

func TestRespondOpenAccept(t *testing.T) {
	e := negotiating(t, withProtobuf(),
		answering("/message", wrapperspb.String("a")),
		answering("/order", order{Name: "a"}),
	)

	w := send(t, e, http.MethodGet, "/message", "", "*/*", "")

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "application/x-protobuf", w.Header().Get(echo.HeaderContentType))

	w = send(t, e, http.MethodGet, "/order", "", "", "")

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "application/json; charset=utf-8", w.Header().Get(echo.HeaderContentType))
}

func TestStandaloneRouterTakesCodecs(t *testing.T) {
	e := negotiating(t, withProtobuf(), answering("/name", wrapperspb.String("a")))

	w := send(t, e, http.MethodGet, "/name", "", "application/x-protobuf", "")

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "application/x-protobuf", w.Header().Get(echo.HeaderContentType))
}

func TestStandaloneRouterDuplicateCodec(t *testing.T) {
	_, err := httprouter.NewProvider(httprouter.ProviderParams{
		Logger: slog.New(slog.DiscardHandler),
		Codecs: []httpnegotiation.Codec{protobuf.Codec{}, protobuf.Codec{}},
	})(plain(), nil)

	require.ErrorIs(t, err, httpnegotiation.ErrDuplicateMediaType)
	assert.Contains(t, err.Error(), `"application/x-protobuf"`)
}
