package httpopenapi

import (
	"log/slog"
	"slices"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httprouter"
)

// documentParams is what ProvideServer builds a server's Document from.
type documentParams struct {
	fx.In

	Spec    Spec
	Codecs  []httpnegotiation.Codec `group:"httpnegotiation:codec"`
	Sources []SchemaSource          `group:"httpopenapi:schema"`
	Logger  *slog.Logger            `                              optional:"true"`
}

// handlerParams is what ProvideServer lists the server's Document as one of its handlers from.
type handlerParams struct {
	fx.In

	Document *Document
}

// ProvideServer stands in for httprouter.ProvideServer: it provides the same server name, built from the same config
// and handlers, and also serves the server's OpenAPI document on its router. docConfig is a constructor returning the
// server's Spec, as httpserver.ProvideServer takes one returning an httpserver.Spec; nil means a zero Spec, and a zero
// Title means name.
//
// The server's *Document is provided to its handlers only: a handler takes it and records its routes through
// Document.On, and a handler listed for two documented servers records into each one's. A handler taking it on a
// server not wired through ProvideServer fails startup with fx's missing-dependency error. The document is built from
// the app's codecs and the schema sources in SchemaGroup, and logs through the app's *slog.Logger, when it has one,
// with the server's name. An invalid name fails startup with ErrInvalidName, and every other failure
// httprouter.ProvideServer reports, it reports the same way.
func ProvideServer(name string, config, docConfig any, handlers ...any) fx.Option {
	if docConfig == nil {
		docConfig = func() Spec { return Spec{} }
	}

	return fx.Module(
		"httpopenapi",
		fx.Provide(fx.Private, docConfig),
		fx.Provide(fx.Private, func(p documentParams) *Document {
			spec := p.Spec

			if spec.Title == "" {
				spec.Title = name
			}

			logger := p.Logger

			if logger != nil {
				logger = logger.With(slog.String("server", name))
			}

			return New(Params{Spec: spec, Codecs: p.Codecs, Sources: p.Sources, Logger: logger})
		}),
		httprouter.ProvideServer(
			name,
			config,
			append(slices.Clone(handlers), func(p handlerParams) *Document { return p.Document })...),
	)
}
