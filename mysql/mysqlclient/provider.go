package mysqlclient

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/XSAM/otelsql"
	"github.com/go-sql-driver/mysql"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// Provider builds a pool from a [Spec]. The Spec's Config is validated, then its Settings are checked, each problem
// under its field path, such as Settings.ReadTimeout; with TLS enabled the CA and key pair are read once, then re-read
// as they rotate, and material that can't be loaded fails the build. A set password is read too, and re-read for every
// new connection. The pool connects lazily: building it pings nothing, though database/sql's connection opener starts
// at once. A Config that names a dialer makes every connection go through it, within Settings.ConnectTimeout; one the
// app doesn't have is among the Config's problems. Such a connection with no socket of its own is checked before it's
// reused, once it has been idle for a second. DATETIME and TIMESTAMP columns scan into time.Time in UTC. The caller
// closes the pool. opts set per-build options, such as [WithName], and a nil Option is skipped.
type Provider func(spec Spec, opts ...Option) (*sql.DB, error)

// ProviderParams is NewProvider's input.
type ProviderParams struct {
	fx.In

	// Logger receives the pools' records: the password's and tlsconfig's, when they're loaded and rotate, and the
	// driver's own log output, the connection errors it reports beside the ones it returns. Nil, or none in the graph,
	// discards them.
	Logger *slog.Logger `optional:"true"`

	// Dialers are the app's dialers, one of which a Spec's Config may name. Nil, or none in the graph, is an app with
	// none, where a Config that names one fails the build.
	Dialers *dialer.Dialers `optional:"true"`

	// TracerProvider and MeterProvider instrument every pool the Provider builds when either is set: each query,
	// statement, transaction and connection gets a client span carrying the SQL text but never the query's arguments,
	// and the database client operation duration metric. The absent one is a no-op, never OpenTelemetry's global. With
	// neither set, pools aren't instrumented.
	TracerProvider trace.TracerProvider `optional:"true"`
	MeterProvider  metric.MeterProvider `optional:"true"`
}

// NewProvider returns a Provider whose pools log through p.Logger and are instrumented through p's providers.
func NewProvider(p ProviderParams) Provider {
	instr := newInstrumentation(p.TracerProvider, p.MeterProvider)
	base := p.Logger

	if base == nil {
		base = slog.New(slog.DiscardHandler)
	}

	return func(spec Spec, opts ...Option) (*sql.DB, error) {
		o := buildOptions(opts)
		logger := base

		if o.name != "" {
			logger = logger.With(slog.String("client", o.name))
		}

		d, err := checkConfig(&spec.Config, p.Dialers)
		if err != nil {
			return nil, fmt.Errorf("validating config: %w", err)
		}

		err = configvalidator.ValidateField(&spec, &spec.Settings)
		if err != nil {
			return nil, fmt.Errorf("validating settings: %w", err)
		}

		driverCfg, err := driverConfig(spec, d, logger)
		if err != nil {
			return nil, err
		}

		mc, err := mysql.NewConnector(driverCfg)
		if err != nil {
			return nil, fmt.Errorf("building connector: %w", err)
		}

		inner := mc

		if instr != nil {
			inner, err = instr.wrap(mc)
			if err != nil {
				return nil, fmt.Errorf("instrumenting connector: %w", err)
			}
		}

		// The address goes on outside the instrumentation, so the error caller sees names the server while otelsql
		// records the driver's own error type.
		db := sql.OpenDB(connector{Connector: inner, addr: driverCfg.Addr, timeout: driverCfg.Timeout})

		db.SetMaxOpenConns(spec.Config.Pool.maxConns())
		db.SetMaxIdleConns(spec.Config.Pool.maxIdleConns())
		db.SetConnMaxLifetime(spec.Pool.connMaxLifetime())
		db.SetConnMaxIdleTime(spec.Pool.connMaxIdleTime())

		return db, nil
	}
}

// driverConfig returns the go-sql-driver config for spec, connecting through d unless it's nil. TLS goes on the config
// itself, so the driver's global registry of named TLS configs is never used.
func driverConfig(spec Spec, d *dialer.Dialer, logger *slog.Logger) (*mysql.Config, error) {
	cfg, interval := spec.Config, spec.ReloadInterval

	// The driver names the server only when native verification is on, and tlsconfig turns it off to verify in its
	// own hooks, so with no server_name the handshake would have no name to verify against. tlsconfig's verifier takes
	// the name when the config is built, and crypto/tls sends none for an IP address, so the host goes in before the
	// build.
	if cfg.TLS.ServerName == "" {
		cfg.TLS.ServerName = cfg.Host
	}

	tlsConfig, err := cfg.TLS.TLSConfig(logger, tlsconfig.WithReloadInterval(interval))
	if err != nil {
		return nil, fmt.Errorf("building tls config: %w", err)
	}

	driverCfg := mysql.NewConfig()
	driverCfg.Net = "tcp"
	driverCfg.Addr = net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.port()))
	driverCfg.User = cfg.User
	driverCfg.DBName = cfg.Database
	driverCfg.Params = sessionParams(spec.Params)
	driverCfg.TLS = tlsConfig
	driverCfg.Timeout = spec.connectTimeout()
	driverCfg.ReadTimeout = spec.ReadTimeout
	driverCfg.WriteTimeout = spec.WriteTimeout
	driverCfg.ParseTime = true
	driverCfg.Loc = time.UTC
	driverCfg.Logger = driverLogger{logger: logger}

	if d != nil {
		driverCfg.DialFunc = dialFunc(d)
	}

	if !cfg.Password.IsSet() {
		return driverCfg, nil
	}

	password, err := cfg.Password.Open(configvalue.Options[string]{
		Name:     "mysql password",
		Logger:   logger,
		Interval: interval,
	})
	if err != nil {
		return nil, fmt.Errorf("opening password: %w", err)
	}

	err = driverCfg.Apply(mysql.BeforeConnect(func(ctx context.Context, c *mysql.Config) error {
		c.Passwd = password.Get(ctx)

		return nil
	}))
	if err != nil {
		return nil, fmt.Errorf("setting password hook: %w", err)
	}

	return driverCfg, nil
}

// utcTimeZone is the session time zone a pool sets unless Settings.Params' time_zone does.
const utcTimeZone = "'+00:00'"

// sessionParams returns params with time_zone defaulting to UTC. The driver labels the wall-clock time the server
// sends as UTC, and the server converts a TIMESTAMP to the session's time zone, the server's own by default, so
// without it every TIMESTAMP on a server whose zone isn't UTC would scan shifted.
func sessionParams(params map[string]string) map[string]string {
	session := maps.Clone(params)

	if session == nil {
		session = map[string]string{}
	}

	// MySQL's variable names aren't case-sensitive, so neither is the override.
	for name := range session {
		if strings.EqualFold(name, "time_zone") {
			return session
		}
	}

	session["time_zone"] = utcTimeZone

	return session
}

// driverLogger hands go-sql-driver's log output, the connection errors it reports beside the ones it returns, to a
// pool's logger at Warn, in place of the driver's default logger on standard error.
type driverLogger struct {
	logger *slog.Logger
}

// Print logs v, formatted as fmt.Sprint formats it.
func (l driverLogger) Print(v ...any) {
	l.logger.LogAttrs(context.Background(), slog.LevelWarn, "mysql driver", slog.String("text", fmt.Sprint(v...)))
}

// connector names the server's address in a failure to connect, which the driver's authentication errors don't, and
// bounds the whole of opening a connection, where the driver's own Timeout stops at the dial. database/sql reopens the
// connections waiting queries need from one goroutine, with a context that never ends, so without the bound a server
// that accepts and never answers would leave the pool unable to open another.
type connector struct {
	driver.Connector

	addr    string
	timeout time.Duration
}

// Connect opens a connection within the timeout, prefixing a failure with the server's address.
func (c connector) Connect(ctx context.Context) (driver.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, fmt.Errorf("connecting to %s: %w", c.addr, err)
	}

	return conn, nil
}

// Option sets a per-build option of a Provider.
type Option func(*options)

// options holds what a Provider's Options set for one build.
type options struct {
	name string
}

// buildOptions applies opts in order, skipping a nil Option.
func buildOptions(opts []Option) options {
	var o options

	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}

	return o
}

// WithName names the pool: every record it logs carries the name as the client attribute, the password's and
// tlsconfig's included. An empty name adds nothing.
func WithName(name string) Option {
	return func(o *options) {
		o.name = name
	}
}

// instrumentation is what instruments every pool a Provider builds. A nil instrumentation instruments nothing.
type instrumentation struct {
	tp trace.TracerProvider
	mp metric.MeterProvider
}

// newInstrumentation returns the instrumentation for the providers given, the absent one replaced by a no-op so
// otelsql never falls back to OpenTelemetry's globals, or nil when neither is given.
func newInstrumentation(tp trace.TracerProvider, mp metric.MeterProvider) *instrumentation {
	if tp == nil && mp == nil {
		return nil
	}

	if tp == nil {
		tp = tracenoop.NewTracerProvider()
	}

	if mp == nil {
		mp = metricnoop.NewMeterProvider()
	}

	return &instrumentation{tp: codeOnlyTracerProvider{tp}, mp: mp}
}

// wrap returns c instrumented by otelsql. otelsql only builds its connector inside OpenDB or from a driver's
// OpenConnector, so c is handed to it as a driver whose OpenConnector returns c, which leaves room for a connector
// around otelsql's. The SQL text is set on explicitly, so a library default can't take it off; otelsql never records
// arguments. The driver answers every call with arguments driver.ErrSkip, its usual signal for database/sql to prepare
// instead, so ErrSkip marks neither a span nor a measurement as failed.
func (i *instrumentation) wrap(c driver.Connector) (driver.Connector, error) {
	wrapped := otelsql.WrapDriver(connectorDriver{c},
		otelsql.WithTracerProvider(i.tp),
		otelsql.WithMeterProvider(i.mp),
		otelsql.WithAttributes(semconv.DBSystemNameMySQL),
		otelsql.WithSpanOptions(otelsql.SpanOptions{DisableQuery: false, DisableErrSkip: true}),
		otelsql.WithDisableSkipErrMeasurement(true),
		otelsql.WithSpanErrorAttributesGetter(errorAttributes),
	)

	// otelsql's driver implements DriverContext whenever the driver it wraps does, as connectorDriver does.
	return wrapped.(driver.DriverContext).OpenConnector("") //nolint:errcheck // the assertion can't fail, see above
}

// connectorDriver is a driver whose connections all come from one connector, for otelsql to wrap.
type connectorDriver struct {
	connector driver.Connector
}

// Open opens a connection through the connector, ignoring name.
func (d connectorDriver) Open(string) (driver.Conn, error) {
	return d.connector.Connect(context.Background())
}

// OpenConnector returns the connector, ignoring name.
func (d connectorDriver) OpenConnector(string) (driver.Connector, error) {
	return d.connector, nil
}
