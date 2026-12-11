package httpproblem

import "net/http"

// StatusCoder is an error carrying the HTTP status its problem renders with. It's Echo's HTTPStatusCoder, so Echo's
// errors, and any error written for Echo's handler, carry their status here too. Without one in the chain, the
// status is 500. As in Echo, a status of 0 means none: the status is 500, and the chain isn't searched further.
type StatusCoder interface {
	error
	StatusCode() int
}

// Titler is an error carrying its problem's title. Without one in the chain, the title is the status's text.
type Titler interface {
	error
	Title() string
}

// Detailer is an error carrying its problem's detail, the human-readable text a client sees. Only an error opting in
// here has text of its own reach the client; an error's message never does.
type Detailer interface {
	error
	Detail() string
}

// Typer is an error carrying its problem's type, a full URI reference written as given. Without one in the chain,
// the type is about:blank.
type Typer interface {
	error
	Type() string
}

// Coder is an error carrying its problem's code, the stable identifier clients switch on. Without one in the chain,
// the code is the status's text in snake_case, or left out for a status without text.
type Coder interface {
	error
	Code() string
}

// Instancer is an error carrying its problem's instance, a URI reference identifying the occurrence. Without one in
// the chain, the instance is the escaped path of the request the problem answers.
type Instancer interface {
	error
	Instance() string
}

// Extender is an error carrying extension members for its problem. They win over an extractor's members of the same
// name, and never replace a defined member.
type Extender interface {
	error
	Extensions() map[string]any
}

// Headerer is an error carrying headers its problem's response is written with by [Writer.WriteError]. Each name,
// whatever its case, replaces every value already set on the response, repeating headers such as Set-Cookie and Vary
// included, so an error carrying one wipes what middleware set under it: carry only headers the error means to own. A
// name with no values removes the header. Content-Type, Content-Encoding, Content-Length and Content-Disposition stay
// the [Writer]'s, so an error naming one has it ignored. Only the outermost Headerer in the chain counts.
type Headerer interface {
	error
	Header() http.Header
}
