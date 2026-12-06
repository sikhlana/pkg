// Package httproutertest serves an fx app's httpserver servers in-process for handler tests. A test lists the modules
// the app's main lists, the server's own module among them, with the server's Config and fakes for its handlers'
// dependencies, and gets an Env serving exactly the handler httpserver would serve: the router with the app's codecs,
// validators and problem rendering, wrapped in the server's middleware and, when the app has telemetry, the server's
// telemetry. No socket is bound. Requests and responses go through the app's own codecs, so a test exercises the
// boundary production runs rather than one it re-chose.
package httproutertest

import (
	"net/http"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpserver/clientip"
)

// New builds and starts an fx app from opts and returns an Env serving the httpserver server name. opts are the app's
// own: httpserver.Module, httprouter.Module, the plug-in modules main lists (httpnegotiation.Module,
// httpvalidation.Module and so on), the server's module, its Config and fakes supplied with fx.Supply. New adds no
// module of its own, and builds only the named server and what it depends on. opts are wrapped in an fx.Module beneath
// the harness's own decoration of httpserver.Provider, so the app's decorations of it stack on the harness's, and the
// codecs Do and Decode use are read in that module, decorations included, as the router reads them. Because they sit
// in a module, opts must be options fx accepts in one: fx.StartTimeout, fx.StopTimeout, fx.RecoverFromPanics and
// fx.Logger or fx.WithLogger are top-level only and fail startup.
//
// The Env serves the server's httpserver.Server.Handler: its router wrapped in its httpserver middleware and, when the
// app has a tracer provider, meter provider or propagator, the server's telemetry, exactly as the server serves it. It
// reads the server's Config through its own decoration of the Provider, and from it gives each request the client IP
// resolver the server's TrustedProxies build, as the server does, and, when its Config enables TLS, the completed
// connection state a TLS connection gives it. Nothing listens: only httpserver.ProvideRunner, which a test doesn't
// list, binds a socket. The app is stopped when t ends.
//
// A failure to build or start the app fails t with fx's error, which names a missing type or tag. A name no server in
// opts is provided under fails t as a missing *httpserver.Server under that name's tag, and a server built by a
// Provider that a decoration in its module replaced without calling the one it was handed fails t, naming it.
func New(t testing.TB, name string, opts ...fx.Option) *Env {
	t.Helper()

	built := map[*httpserver.Server]httpserver.Config{}

	var (
		server *httpserver.Server
		codecs []httpnegotiation.Codec
	)

	// The test's options go in a module of their own, so a decoration of the Provider among them, such as the drain
	// delay httphealth has an app add, stacks on the harness's root decoration rather than clashing with it. The server
	// and the codecs are read inside that module, where a decoration of the codec group applies as it does to the
	// router.
	capture := fx.Invoke(fx.Annotate(
		func(s *httpserver.Server, cs []httpnegotiation.Codec) {
			server, codecs = s, cs
		},
		fx.ParamTags(httpserver.NameTag(name), httpnegotiation.CodecGroup),
	))

	app := fxtest.New(t,
		fx.Module("httproutertest", append(slices.Clone(opts), capture)...),
		fx.Decorate(func(p httpserver.Provider) httpserver.Provider {
			return func(cfg httpserver.Config, h http.Handler, o ...httpserver.Option) (*httpserver.Server, error) {
				s, err := p(cfg, h, o...)
				if err == nil {
					built[s] = cfg
				}

				return s, err
			}
		}),
	)

	app.RequireStart()
	t.Cleanup(app.RequireStop)

	cfg, ok := built[server]
	require.Truef(t, ok, "httproutertest: server %q wasn't built through httpserver.Provider: "+
		"a decoration in its module replaced the Provider without calling it", name)

	// The real Provider already built a resolver from these proxies.
	resolver, err := clientip.New(cfg.TrustedProxies)
	require.NoErrorf(t, err, "httproutertest: server %q: building client ip resolver", name)

	n, err := httpnegotiation.NewNegotiator(codecs...)
	require.NoErrorf(t, err, "httproutertest: server %q: building negotiator", name)

	return &Env{name: name, handler: server.Handler(), resolver: resolver, codecs: n.Codecs(), tls: cfg.TLS.Enabled}
}
