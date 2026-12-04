package httpproblem

import (
	"context"

	"go.uber.org/fx"
)

// Extractor returns extension members to add to a problem, from the context of the request it answers, such as a
// trace id from the request's span. Returning no members adds nothing. An error's own members win over an
// extractor's of the same name.
type Extractor func(ctx context.Context) map[string]any

// ExtractorGroup is the fx group tag extractors are plugged in through. httprouter collects it, so an extractor in it
// reaches every router in the app. ProvideExtractor registers into it.
const ExtractorGroup = `group:"httpproblem:extractor"`

// ProvideExtractor plugs the extractor constructor builds from the graph into ExtractorGroup. constructor can take
// any parameters fx can supply, and must return an httpproblem.Extractor, optionally followed by an error: returning
// a func literal from it is fine, but one declared to return a bare func(context.Context) map[string]any is provided
// under that type and never reaches the group, with no error. A nil Extractor from constructor reaches the group, and
// NewWriter leaves it out.
func ProvideExtractor(constructor any) fx.Option {
	return fx.Provide(fx.Annotate(constructor, fx.ResultTags(ExtractorGroup)))
}
