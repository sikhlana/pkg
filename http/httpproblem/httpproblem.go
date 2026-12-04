// Package httpproblem renders Go errors as RFC 9457 problem details, for an fx app's routers and plain net/http
// handlers alike. An error opts in to every member a client sees through small interfaces (StatusCoder, Titler,
// Detailer, Typer, Coder, Instancer and Extender), so an error implementing none renders as a bare 500 that never
// reveals its message. Extractors add members to every problem and plug in once, through ExtractorGroup, for the
// whole app. The package imports neither Echo nor any router; http/httprouter collects the extractors and renders
// its errors through it.
package httpproblem
