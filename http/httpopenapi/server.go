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

// ProvideServer stands in for httprouter.ProvideServer: it provides the same server name, built from the same
// httprouter.Spec spec returns and the same handlers, and also serves the server's OpenAPI document on its router.
// docSpec is a constructor returning the document's [Spec], as spec returns the router's; nil means a zero Spec, and a
// zero [Settings.Title] means name.
//
// The server's *Document is provided to its handlers only: a handler takes it and records its routes through
// Document.On, and a handler listed for two documented servers records into each one's. A handler taking it on a
// server not wired through ProvideServer fails startup with fx's missing-dependency error. The document is built from
// the app's codecs and the schema sources in SchemaGroup, and logs through the app's *slog.Logger, when it has one,
// with the server's name. spec, name and handlers go to httprouter.ProvideServer as they are, so ProvideServer fails
// startup wherever it would, the same way: an invalid name with [ErrInvalidName], a spec returning anything but an
// httprouter.Spec, such as the router's Config, with [ErrInvalidBuild], naming the server, and every other failure
// httprouter reports.
func ProvideServer(name string, spec, docSpec any, handlers ...any) fx.Option {
	if docSpec == nil {
		docSpec = func() Spec { return Spec{} }
	}

	return fx.Module(
		"httpopenapi",
		fx.Provide(fx.Private, docSpec),
		fx.Provide(fx.Private, func(p documentParams) *Document {
			docs := p.Spec

			if docs.Title == "" {
				docs.Title = name
			}

			logger := p.Logger

			if logger != nil {
				logger = logger.With(slog.String("server", name))
			}

			return New(Params{Spec: docs, Codecs: p.Codecs, Sources: p.Sources, Logger: logger})
		}),
		httprouter.ProvideServer(
			name,
			spec,
			append(slices.Clone(handlers), func(p handlerParams) *Document { return p.Document })...),
	)
}
