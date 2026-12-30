# http/httpproblem

RFC 9457 problem details for an fx app's [http/httprouter](../httprouter/README.md) routers and plain net/http middleware alike: errors opt in to every member a client sees, carry their own type, code and extension members, and extractors add members to every problem.

## Configuration

httpproblem has no Config. What a problem carries is the error's to say, and which extractors an app runs is developer wiring: plug one in with ProvideExtractor.

## Exported Members

| Name | Description |
|------|-------------|
| StatusCoder | An error carrying its problem's status, StatusCode() int. It's Echo's HTTPStatusCoder, so Echo's errors and httpnegotiation's carry it too. Without one, the status is 500, and a status of 0 means none, as in Echo: the status is 500 and the chain isn't searched further. |
| StatusCoder.StatusCode | The HTTP status the problem renders with, or 0 for none. |
| Titler | An error carrying its problem's title. Without one, the title is the status's text. |
| Titler.Title | The problem's title. |
| Detailer | An error carrying its problem's detail. Only an error opting in here has text of its own reach the client; an error's message never does. |
| Detailer.Detail | The problem's detail, the text a client sees. |
| Typer | An error carrying its problem's type, a full URI reference written as given. Without one, the type is about:blank. |
| Typer.Type | The problem's type, a URI reference written as given. |
| Coder | An error carrying its problem's code, the stable identifier clients switch on. Without one, the code is the status's text in snake_case, left out for a status without text. |
| Coder.Code | The problem's code. |
| Instancer | An error carrying its problem's instance. Without one, the instance is the request's escaped path. |
| Instancer.Instance | The problem's instance, a URI reference identifying the occurrence. |
| Extender | An error carrying extension members. They win over an extractor's of the same name, and never replace a defined member. |
| Extender.Extensions | The extension members to add to the problem. A member named after a defined one is dropped. |
| Headerer | An error carrying headers its problem's response is written with. Only the outermost one in the chain counts; its headers aren't merged with a wrapped one's. |
| Headerer.Header | The headers to set on the response before its status. Each name, whatever its case, replaces every value already set, repeating headers such as Set-Cookie and Vary included, so carry only headers the error means to own. A name with no values removes the header. Content-Type, Content-Encoding, Content-Length and Content-Disposition are the writer's and are ignored. |
| Details | A problem: Type, Code, Title, Status, Detail, Instance and Extensions. |
| Details.Type | A URI reference identifying the kind of problem. Left out of the encoding when empty. |
| Details.Code | The stable identifier clients switch on. Left out of the encoding when empty. |
| Details.Title | A short summary of the kind of problem. |
| Details.Status | The HTTP status the problem is written with. |
| Details.Detail | The human-readable explanation of this occurrence. Left out of the encoding when empty. |
| Details.Instance | A URI reference identifying this occurrence. Left out of the encoding when empty. |
| Details.Extensions | Further members, encoded at the top level after the defined ones and sorted by name. One named after a defined member is dropped. |
| Details.MarshalJSON | Encodes type, code, title, status, detail and instance in that order, leaving out the empty optional ones, then the extension members sorted by name, dropping any named after a defined member. Fails when an extension member can't be encoded. |
| Details.UnmarshalJSON | Decodes a problem body, the inverse of MarshalJSON, replacing every member: the defined members by name, every other member into Extensions as encoding/json decodes into any (numbers are float64), and Extensions nil when there are none. As RFC 9457 asks, a null defined member counts as absent, and one of the wrong JSON type is dropped, left at its zero value and not moved into Extensions, so a code that isn't a string is lost. Status takes any JSON number holding an integer that fits an int, such as 409.0; a fraction is ignored. An absent, empty or ignored type is about:blank. Any JSON object decodes, even one without title or status, so check Status. A null body leaves the problem unchanged. Well-formed JSON that isn't an object or null fails with a *json.UnmarshalTypeError naming Details, leaving the problem unchanged. Embedding Details in a struct takes over that struct's JSON encoding and decoding, so carry a problem in a named field. |
| ContentType | The media type problems are written with: application/problem+json. |
| From | Builds the problem answering a request for an error. Each member comes from the outermost error in the chain implementing its interface, and defaults as each interface says. Extensions are a copy of the error's own. |
| Writer | Writes errors as problems, adding the members of the extractors it's built with. The zero Writer has none. Safe for concurrent use. |
| NewWriter | Returns a Writer adding the given extractors' members to every problem, leaving out a nil extractor. |
| Writer.WriteError | Writes the problem From builds for an error, with the extractors' members and the error's own winning on a shared name. Encodes before writing, and drops the extension members when one can't be encoded. Applies the headers of the outermost Headerer in the chain first, then removes Content-Encoding, Content-Length and Content-Disposition, which described the body the problem replaces, and sets Content-Type, so the writer's own headers win. |
| Extractor | A function of the request's context returning extension members to add to every problem, such as a trace id. Returning none adds nothing. |
| ExtractorGroup | The fx group tag extractors plug in through: group:"httpproblem:extractor". httprouter collects it. |
| ProvideExtractor | Plugs the extractor a constructor builds from the graph into ExtractorGroup. The constructor must return httpproblem.Extractor: one declared to return a bare func(context.Context) map[string]any never reaches the group, with no error. |

## Usage

An error shapes its problem by implementing the interfaces it needs. A validation failure with a stable code and per-field errors:

```go
type ValidationError struct {
	Fields map[string]string
}

func (e *ValidationError) Error() string   { return "validation failed" }
func (e *ValidationError) StatusCode() int { return http.StatusBadRequest }
func (e *ValidationError) Code() string    { return "validation_failed" }
func (e *ValidationError) Extensions() map[string]any {
	return map[string]any{"errors": e.Fields}
}
```

renders, for POST /orders, as:

```json
{"type":"about:blank","code":"validation_failed","title":"Bad Request","status":400,"instance":"/orders","errors":{"name":"is required"}}
```

Each interface is found along the error's chain, so wrapping with fmt.Errorf keeps the problem, and an outer status beats a wrapped one. An error implementing none renders as a 500 with no detail: its message never reaches the client. httprouter logs it, from 0.17.0, and records it on the request's span; a caller using the Writer outside httprouter logs it itself.

### Response headers

An error raised far from the ResponseWriter, in a service or a client wrapper, can still say when to retry or how to authenticate by implementing Headerer:

```go
type UnavailableError struct {
	RetryAfter time.Duration
}

func (e *UnavailableError) Error() string   { return "upstream unavailable" }
func (e *UnavailableError) StatusCode() int { return http.StatusServiceUnavailable }
func (e *UnavailableError) Header() http.Header {
	return http.Header{"Retry-After": {strconv.Itoa(int(math.Ceil(e.RetryAfter.Seconds())))}}
}
```

renders as a 503 problem with `Retry-After`, replacing any `Retry-After` a handler set earlier. Every name an error carries replaces what's set under it, repeating headers too: an error carrying `Set-Cookie` or `Vary` wipes the CSRF cookie or the CORS `Vary: Origin` middleware set, so carry only headers the error means to own. Header() on an error is taken as its problem's response headers, so don't wrap and return an error whose Header() means something else, such as the headers of an upstream response, or they're replayed to your client: translate it into an error of your own.

### Standalone

A plain net/http middleware, such as auth wrapped around a router through httpserver, writes the same problems a router does:

```go
w := httpproblem.NewWriter()

auth := func(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.WriteError(rw, r, unauthorizedError{}) // StatusCode 401, Code "missing_token"
			return
		}

		next.ServeHTTP(rw, r)
	})
}
```

### With fx

httprouter collects the extractor group from 0.5.0. Provide an extractor once, beside it, and every router's problems carry its members, with no per-server wiring:

```go
app := kernel.New(kernel.Options{
	// ...
	Shared: fx.Options(
		httpserver.Module, httprouter.Module,
		httpproblem.ProvideExtractor(func() httpproblem.Extractor {
			return func(ctx context.Context) map[string]any {
				sc := trace.SpanContextFromContext(ctx)
				if !sc.HasTraceID() {
					return nil
				}

				return map[string]any{"trace_id": sc.TraceID().String()}
			}
		}),
		api.Module,
	),
})
```

Middleware of your own collects the same group in its fx.In, and builds a Writer from it:

```go
type AuthParams struct {
	fx.In

	Extractors []httpproblem.Extractor `group:"httpproblem:extractor"`
}

func NewAuth(p AuthParams) *Auth {
	return &Auth{problems: httpproblem.NewWriter(p.Extractors...)}
}
```
