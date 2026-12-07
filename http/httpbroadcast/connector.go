package httpbroadcast

import (
	"context"
	"fmt"
	"log/slog"
	"net"

	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httpserver"
)

// mode is the name Module registers the connector under.
const mode = "http"

// Resolver resolves a host name to addresses. *net.Resolver implements it; tests supply their own.
type Resolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// Params is New's input.
type Params struct {
	fx.In

	// Config is the connector's section. It's validated when a half opens, never when the connector is built.
	Config Config

	// ServerProvider builds the server frames arrive on, when the subscribe half opens.
	ServerProvider httpserver.Provider

	// ClientProvider builds the client frames are sent with, when the publish half opens.
	ClientProvider httpclient.Provider

	// Resolver resolves Config.Publish.Service on every broadcast. Nil, or none in the graph, means net.DefaultResolver.
	Resolver Resolver `optional:"true"`

	// Logger receives every peer that didn't accept a frame, and the keys' records as they load and rotate. Nil, or
	// none in the graph, discards them.
	Logger *slog.Logger `optional:"true"`

	// MeterProvider counts every peer that didn't accept a frame, on broadcast.http.peer.failures. Nil, or none in
	// the graph, counts nothing, and OpenTelemetry's global is never read.
	MeterProvider metric.MeterProvider `optional:"true"`
}

// Connector is the http broadcast connector. Building it reads, binds and dials nothing: the publish half builds its
// client and reads its keys when it opens, and the subscribe half builds and binds its server and reads its keys when
// it opens. Each half validates the whole Config first.
type Connector struct {
	cfg      Config
	servers  httpserver.Provider
	clients  httpclient.Provider
	resolver Resolver
	logger   *slog.Logger
	failures metric.Int64Counter
}

// New returns a Connector over p. It fails only when its metric instrument can't be created.
func New(p Params) (*Connector, error) {
	mp := p.MeterProvider

	if mp == nil {
		mp = metricnoop.NewMeterProvider()
	}

	failures, err := mp.Meter("go.saifmahmud.name/pkg/http/httpbroadcast").Int64Counter(
		"broadcast.http.peer.failures",
		metric.WithDescription("Number of peers that didn't accept a broadcast frame."),
		metric.WithUnit("{peer}"),
	)
	if err != nil {
		return nil, fmt.Errorf("creating metric instrument: %w", err)
	}

	resolver := p.Resolver

	if resolver == nil {
		resolver = net.DefaultResolver
	}

	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &Connector{
		cfg:      p.Config,
		servers:  p.ServerProvider,
		clients:  p.ClientProvider,
		resolver: resolver,
		logger:   logger,
		failures: failures,
	}, nil
}

// AsResolver annotates r, a Resolver or a constructor returning one, to provide it as the connector's Resolver.
func AsResolver(r any) any {
	return fx.Annotate(r, fx.As(new(Resolver)))
}

// WithResolver supplies r as the connector's Resolver.
func WithResolver(r Resolver) fx.Option {
	return fx.Supply(AsResolver(r))
}

// openKeys opens each key, so it's re-read as its file rotates.
func (c *Connector) openKeys(keys []configvalue.String, half string) ([]*configvalue.Reloader[string], error) {
	opened := make([]*configvalue.Reloader[string], 0, len(keys))

	for i, k := range keys {
		r, err := k.Open(configvalue.Options[string]{
			Name:   "broadcast pre-shared key",
			Attrs:  []slog.Attr{slog.String("half", half), slog.Int("index", i)},
			Logger: c.logger,
		})
		if err != nil {
			return nil, fmt.Errorf("opening %s pre-shared key %d: %w", half, i, err)
		}

		opened = append(opened, r)
	}

	return opened, nil
}
