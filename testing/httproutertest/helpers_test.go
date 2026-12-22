package httproutertest_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpvalidation"
)

// testType is the media type testCodec claims.
const testType = "application/x-test"

// note is the one type testCodec encodes and decodes.
type note struct {
	Text string
}

// testCodec claims application/x-test for note alone, writing it as "note:" followed by its text. It declares no
// order, so it comes before httpnegotiation's JSON at 100.
type testCodec struct{}

func (testCodec) MediaTypes() []string { return []string{testType} }

func (testCodec) ContentType() string { return testType }

func (testCodec) CanDecode(target any) bool {
	_, ok := target.(*note)

	return ok
}

func (testCodec) CanEncode(v any) bool {
	switch v.(type) {
	case note, *note:
		return true
	default:
		return false
	}
}

func (testCodec) Decode(r io.Reader, target any) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}

	text, ok := strings.CutPrefix(string(b), "note:")

	if !ok {
		return errors.New("missing note prefix")
	}

	target.(*note).Text = text

	return nil
}

func (testCodec) Encode(w io.Writer, v any) error {
	n, ok := v.(note)

	if !ok {
		n = *v.(*note)
	}

	_, err := io.WriteString(w, "note:"+n.Text)

	return err
}

// anyCodec claims application/x-any and encodes any value as "any". It only writes.
type anyCodec struct{}

func (anyCodec) MediaTypes() []string { return []string{"application/x-any"} }

func (anyCodec) ContentType() string { return "application/x-any" }

func (anyCodec) CanDecode(any) bool { return false }

func (anyCodec) CanEncode(any) bool { return true }

func (anyCodec) Decode(io.Reader, any) error { return errors.New("anyCodec only writes") }

func (anyCodec) Encode(w io.Writer, _ any) error {
	_, err := io.WriteString(w, "any")

	return err
}

// store is the dependency the sites handler takes, faked in tests as a service would.
type store interface {
	Sites() []string
}

type fakeStore []string

func (f fakeStore) Sites() []string { return f }

// site is the body POST /sites binds.
type site struct {
	Domain string     `json:"domain"          validate:"required"`
	Items  []siteItem `json:"items,omitempty" validate:"dive"`
}

// siteItem is one line of a site.
type siteItem struct {
	Qty int `json:"qty" validate:"gte=1"`
}

// siteExistsError renders as a 409 problem with code site_exists.
type siteExistsError struct{}

func (siteExistsError) Error() string { return "site exists" }

func (siteExistsError) StatusCode() int { return http.StatusConflict }

func (siteExistsError) Code() string { return "site_exists" }

// sitesParams is newSites' input.
type sitesParams struct {
	fx.In

	Store store
}

// newSites builds the handler under test: GET /sites lists the store's sites, POST /sites binds and validates a site,
// answering 409 for example.com, GET /ip answers the client IP, and GET /users/:id answers the id.
func newSites(p sitesParams) httprouter.Handler {
	return httprouter.RegisterFunc(func(g *echo.Group) {
		g.GET("/sites", func(c *echo.Context) error {
			return httpnegotiation.Respond(c, http.StatusOK, p.Store.Sites())
		})
		g.POST("/sites", func(c *echo.Context) error {
			var s site

			if err := c.Bind(&s); err != nil {
				return err
			}

			if err := c.Validate(&s); err != nil {
				return err
			}

			if s.Domain == "example.com" {
				return siteExistsError{}
			}

			return httpnegotiation.Respond(c, http.StatusCreated, &s)
		})
		g.GET("/ip", func(c *echo.Context) error {
			return c.String(http.StatusOK, c.RealIP())
		})
		g.GET("/users/:id", func(c *echo.Context) error {
			return c.String(http.StatusOK, c.Param("id"))
		})
	})
}

// seen is what GET or POST /inspect saw of the request.
type seen struct {
	ContentType   string `json:"content_type"`
	ContentLength int64  `json:"content_length"`
	Accept        string `json:"accept"`
	Authorization string `json:"authorization"`
	Cookie        string `json:"cookie"`
	Host          string `json:"host"`
	RemoteAddr    string `json:"remote_addr"`
	Scheme        string `json:"scheme"`
	TLSServerName string `json:"tls_server_name"`
	Body          string `json:"body"`
}

// inspect serves /inspect, answering what it saw of the request as JSON, its scheme as Echo reports it, /note, answering a note through
// httpnegotiation.Respond, and /raw/:type, answering a body of that media type.
func inspect() httprouter.Handler {
	return httprouter.RegisterFunc(func(g *echo.Group) {
		g.Any("/inspect", func(c *echo.Context) error {
			r := c.Request()

			b, err := io.ReadAll(r.Body)
			if err != nil {
				return err
			}

			var cookie, serverName string

			if r.TLS != nil {
				serverName = r.TLS.ServerName
			}

			if ck, ckErr := r.Cookie("session"); ckErr == nil {
				cookie = ck.Value
			}

			return c.JSON(http.StatusOK, seen{
				ContentType:   r.Header.Get("Content-Type"),
				ContentLength: r.ContentLength,
				Accept:        r.Header.Get("Accept"),
				Authorization: r.Header.Get("Authorization"),
				Cookie:        cookie,
				Host:          r.Host,
				RemoteAddr:    r.RemoteAddr,
				Scheme:        c.Scheme(),
				TLSServerName: serverName,
				Body:          string(b),
			})
		})
		g.GET("/note", func(c *echo.Context) error {
			c.Response().Header().Set("X-Authorization", c.Request().Header.Get("Authorization"))

			return httpnegotiation.Respond(c, http.StatusOK, note{Text: "hi"})
		})
		g.GET("/bare-validation", func(c *echo.Context) error {
			c.Response().Header().Set("Content-Type", "application/problem+json")

			return c.String(
				http.StatusUnprocessableEntity,
				`{"code":"validation_failed","title":"Unprocessable Entity","status":422}`,
			)
		})
		g.GET("/null-validation", func(c *echo.Context) error {
			c.Response().Header().Set("Content-Type", "application/problem+json")

			return c.String(http.StatusUnprocessableEntity,
				`{"code":"validation_failed","title":"Unprocessable Entity","status":422,"errors":null}`)
		})
		g.GET("/context", func(c *echo.Context) error {
			return c.String(http.StatusOK, fmt.Sprint(c.Request().Context().Err()))
		})
		g.GET("/empty", func(c *echo.Context) error {
			return c.NoContent(http.StatusNoContent)
		})
		g.GET("/raw/:type/:subtype", func(c *echo.Context) error {
			return c.Blob(http.StatusOK, c.Param("type")+"/"+c.Param("subtype"), []byte("garbage"))
		})
	})
}

// apiConfig is the app's config, from which the api server's module takes its router Config, as a service's would.
type apiConfig struct {
	API httprouter.Config
}

// apiModule is the api server's module, as a service's server package would declare it: the sites and inspect
// handlers, and an httpserver middleware setting X-Served-By.
var apiModule = fx.Options(
	httprouter.ProvideServer(
		"api",
		func(cfg apiConfig) httprouter.Spec { return httprouter.Spec{Config: cfg.API} },
		newSites,
		inspect,
	),
	httpserver.ProvideMiddleware("api", func() httpserver.Middleware {
		return httpserver.MiddlewareFunc(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
			w.Header().Set("X-Served-By", "api")
			next.ServeHTTP(w, r)
		})
	}),
)

// appModules are the modules the app's main lists, the test codec among them.
func appModules() fx.Option {
	return fx.Options(
		httpserver.Module,
		httprouter.Module,
		httpnegotiation.Module,
		httpnegotiation.ProvideCodec(func() httpnegotiation.Codec { return testCodec{} }),
		httpvalidation.Module,
	)
}

// apiApp is everything a test of the api server lists: the app's modules, the api module, its config and a fake store.
func apiApp(cfg apiConfig) fx.Option {
	return fx.Options(
		appModules(),
		apiModule,
		fx.Supply(cfg),
		fx.Supply(fx.Annotate(fakeStore{"a.test", "b.test"}, fx.As(new(store)))),
	)
}

// failRecorder is a testing.TB that records failures instead of failing the real test. FailNow ends the goroutine
// calling it, as the real one does, so expectFailure runs the harness on a goroutine of its own.
type failRecorder struct {
	testing.TB

	mu     sync.Mutex
	msgs   []string
	failed bool
}

func (f *failRecorder) Errorf(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.failed = true
	f.msgs = append(f.msgs, fmt.Sprintf(format, args...))
}

func (f *failRecorder) FailNow() {
	f.mu.Lock()
	f.failed = true
	f.mu.Unlock()

	runtime.Goexit()
}

// expectFailure runs run against a failRecorder, requires it to fail, and returns its failure messages.
func expectFailure(t *testing.T, run func(tb testing.TB)) string {
	t.Helper()

	f := &failRecorder{TB: t}
	done := make(chan struct{})

	go func() {
		defer close(done)

		run(f)
	}()

	<-done

	f.mu.Lock()
	defer f.mu.Unlock()

	require.True(t, f.failed, "the harness should have failed the test")

	return strings.Join(f.msgs, "\n")
}

// keyPair writes a self-signed server key pair into a temporary directory and returns file URIs for the certificate
// and the key, as an operator's config would give them.
func keyPair(t *testing.T) (string, string) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "api.test"},
		DNSNames:     []string{"api.test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")

	require.NoError(t, os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600))
	require.NoError(t, os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600))

	return "file://" + certFile, "file://" + keyFile
}
