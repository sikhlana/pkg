# http/httprouter

Routes HTTP for an fx app's servers on [Echo v5](https://echo.labstack.com). One call declares an [http/httpserver](../httpserver/README.md) server, its router settings and the handlers that mount its routes; every router gets the same request handling, renders errors as RFC 9457 problem details and names the request's trace span after the matched route.

## Configuration

One Config per server, holding the server's operator config beside the router's. configloader validates it when it loads it; the Provider validates the Config it's handed too.

| Field | Type | Description |
|-------|------|-------------|
| host, port, shutdown_timeout, tls, trusted_proxies, public_endpoint | httpserver.Config | The server's operator config, squashed into the same block, validated as httpserver defines it. See [http/httpserver](../httpserver/README.md#configuration). |
| cors.enabled | bool | Installs the CORS middleware. Disabled settings aren't validated, so they can be staged. |
| cors.allow_origins | []string | The origins allowed, each scheme://host[:port] and matched exactly, ignoring case, or * for any. At least one is required. |
| csrf.cookie_domain | string | The CSRF cookie's Domain attribute. Empty sends none. |
| csrf.cookie_secure | bool | Marks the CSRF cookie Secure. Required with Settings.CSRF.CookieSameSite none. |
| csrf.trusted_origins | []string | Origins, each scheme://host[:port] and never *, whose cross-site requests pass without a CSRF token when they carry a Sec-Fetch-Site header. Validated whether or not CSRF is on. |

The router's contract and tuning are the developer's, the same in every environment, so they're Settings in the server's Spec, beside its Config, with no mapstructure keys. Settings embeds httpserver's Settings, so the server's timeouts, drain delay, TLS reload interval and unencrypted HTTP/2 sit beside the router's fields; see [http/httpserver](../httpserver/README.md#configuration) for those.

| Field | Type | Description |
|-------|------|-------------|
| BodyLimit | configsize.Bytes | Bounds a request body, such as 2 * configsize.KiB; a larger one is rejected with a 413. Zero means 1 MiB. |
| ContextTimeout | time.Duration | Ends each request's context after it; a handler that fails because of it renders a 503. Zero means 2.5s. |
| CORS.AllowMethods | []string | The methods a preflight allows. Empty means the route's own methods, or GET, HEAD, PUT, PATCH, POST and DELETE. |
| CORS.AllowHeaders | []string | The request headers a preflight allows. Empty echoes the headers the preflight asks for. |
| CORS.AllowCredentials | bool | Lets requests carry credentials. Can't be paired with the * origin. |
| CORS.ExposeHeaders | []string | The response headers a client may read. |
| CORS.MaxAge | int | How long, in seconds, a client may cache a preflight's answer. Zero sends no Access-Control-Max-Age. |
| CSRF.Enabled | bool | Installs the CSRF middleware. Disabled settings aren't checked. |
| CSRF.TokenLength | uint8 | The length of a generated token. Zero means 32. |
| CSRF.TokenLookup | string | Where a request's token is read from: comma-separated source:name entries, with source header, query, form or param (a path parameter); a header entry may add :prefix to cut. Empty means header:X-CSRF-Token. A cookie source is refused: the token would be checked against the cookie it came from, so the check would always pass. |
| CSRF.ContextKey | string | The key a handler reads the request's token under, to render it into a form. Empty means csrf. |
| CSRF.CookieName | string | The cookie holding the token. Empty means _csrf. |
| CSRF.CookiePath | string | The cookie's Path attribute. Empty sends none. |
| CSRF.CookieMaxAge | int | The cookie's lifetime in seconds. Zero means 86400. |
| CSRF.CookieHTTPOnly | bool | Marks the cookie HttpOnly. |
| CSRF.CookieSameSite | string | The cookie's SameSite mode: default, lax, strict or none. Empty means default. |

Config problems are reported as httpserver reports them: every validate tag's together, the server's host and port among them, then, once those pass, the cross-field checks. Enabled CORS with no origin fails with ErrCORSNoOrigins, and an origin that isn't scheme://host[:port] with ErrInvalidOrigin, both under cors.allow_origins; a malformed trusted origin fails with ErrInvalidOrigin under csrf.trusted_origins. The Provider checks the Settings once the Config passes, each problem under its field path: a negative BodyLimit, ContextTimeout or MaxAge fails its validate tag; with CORS enabled, * with CORS.AllowCredentials fails with ErrCORSWildcardCredentials under Settings.CORS.AllowCredentials; with CSRF enabled, an unknown CookieSameSite fails with ErrCSRFInvalidSameSite, none without csrf.cookie_secure with ErrCSRFSameSiteNoneRequiresSecure, and a malformed TokenLookup with ErrCSRFInvalidTokenLookup. httpserver's Settings are checked by httpserver's Provider when it builds the server. A request whose Sec-Fetch-Site header says it's same-origin passes CSRF without a token.

**Keep ContextTimeout below WriteTimeout.** The 2.5s default sits below httpserver's 10s write timeout, so a slow handler gives up and renders a 503 before net/http cuts the connection. Raising ContextTimeout past WriteTimeout lets net/http cut a response the handler is still writing; the check doesn't couple the two, since streaming handlers extend their own deadlines.

Upgrading to 0.20.0: the pagination helpers are methods on Pages, and the functions are gone. Take the Pages out of the arguments and call the method on it: `pagination.Cursor(c, p, q, fetch, key)` is now `p.Cursor(c, q, fetch, key)`, and `pagination.Offset` and `pagination.Simple` change the same way.

Upgrading to 0.17.0: the router logs a new Error record, `http request failed`, for each error that renders as a 5xx, a 503 a handler answers on purpose included, so an app that alerts on Error records can see new alerts. The `http handler panicked` record gains `method` and `route`. There's nothing to change in code or config; see [Logging](#logging).

Upgrading to 0.16.0: the router requires http/httpvalidation 0.5.0 and http/httppagination 0.5.0, so every 422 validation problem's entries, the page-size cap's included, name their field by `path`, an array of segments (`["items", 1, "qty"]`), in place of `field`, carry no `message`, and merge in path order. A frontend reading `field` or `message`, and a handler test asserting on `FieldError.Field`, change as [httpvalidation's 0.5.0 note](../httpvalidation/README.md#configuration) says. The new precognition package changes nothing for a route that doesn't use For.

Upgrading to 0.15.0: `body_limit`, `context_timeout`, `cors.allow_methods`, `cors.allow_headers`, `cors.allow_credentials`, `cors.expose_headers`, `cors.max_age`, `csrf.enabled`, `csrf.token_length`, `csrf.token_lookup`, `csrf.context_key`, `csrf.cookie_name`, `csrf.cookie_path`, `csrf.cookie_max_age`, `csrf.cookie_http_only` and `csrf.cookie_same_site` are no longer operator config: each is the Settings field of the same name in Go (`Settings.BodyLimit`, `Settings.ContextTimeout`, `Settings.CORS.AllowMethods` and so on, `Settings.CSRF.Enabled` and so on), set in code in the server's Spec, and httpserver 0.11.0's moved keys, `read_timeout`, `read_header_timeout`, `write_timeout` and `idle_timeout`, are fields of its embedded Settings. Remove them from config files, where they now fail startup as unknown keys unless the app allows unknown keys, and from the environment, such as `MY_SVC_API_BODY_LIMIT`: a stale variable is ignored without a word, and the router falls back to its Settings or the defaults, so CSRF set on through the environment is off. `CORSConfig` keeps only `Enabled` and `AllowOrigins`, beside a new `CORSSettings`, and `CSRFConfig` keeps only `CookieDomain`, `CookieSecure` and `TrustedOrigins`, beside a new `CSRFSettings`; trusted origins are now checked whether or not CSRF is on, and the cross-field and CSRF checks fail the router's build rather than the config's load. A `ProvideServer` constructor returns an `httprouter.Spec` instead of an `httprouter.Config`, and one still returning a Config fails startup with ErrInvalidBuild; the Provider takes the Spec. Server names are now lowercase letters, digits, `-` and `_` only: a capital or a dot fails startup with ErrInvalidName.

## Exported Members

### httprouter

| Name | Description |
|------|-------------|
| Module | Provides the Provider, over the app's *slog.Logger when it has one. List it beside httpserver.Module. |
| ProvideServer | Provides the httpserver server under a name, serving a router built from the Spec a constructor returns and the Handlers the handler constructors return; the server is built from the Spec's embedded httpserver Config and Settings. The server runs, takes middleware and is injected through httpserver under the same name, and is built only when something injects it. The Handlers are built for that server alone; a handler constructor listed for two servers builds one for each, and one returning a nil Handler leaves it out. An invalid name fails startup with ErrInvalidName, a name httpserver.ProvideServer also provides fails it, a constructor that doesn't return a Spec fails it in every command with ErrInvalidBuild, and so does a handler constructor whose result isn't a Handler. Every failure to build the router names the server. Takes no fx annotations. |
| Handler | Mounts its routes on a router: Register(g *echo.Group). |
| Handler.Register | Registers the handler's routes on a group of its own, with no prefix. Middleware added with g.Use runs only on routes registered on g afterwards. |
| Mount | Returns a Handler serving a net/http handler for every method under a prefix, with the prefix stripped from the path it sees. Paths outside the prefix, and the bare prefix itself, get the router's own answers; the handler answers every other path under it. The span is named for the route PREFIX/*. A prefix that's empty, doesn't start with / or ends with / fails the build with ErrInvalidPrefix, wrapped in ErrRouteRegistration. |
| RegisterFunc | Adapts a function taking the handler's group to a Handler, with the same scope as any handler's routes and middleware. |
| RegisterFunc.Register | Calls the function. |
| Provider | Builds a router, an *echo.Echo, from a Spec, Handlers and any Options. Validates the Config, then checks the Settings but httpserver's, leaves out a nil Handler (or a nil pointer or func), and fails with ErrRouteRegistration when a handler panics while registering. Skips a nil Option. A decoration passes the Options on to keep them. |
| Option | A per-build setting of a Provider. |
| WithName | Names the router: every record it logs carries the name as server. An empty name adds nothing. ProvideServer passes it for every server. |
| ProviderParams | NewProvider's input: an optional Logger, the codecs, the problem extractors, and the validators and rules. |
| ProviderParams.Logger | Receives the routers' records, and Echo's own. Nil discards them. |
| ProviderParams.Codecs | The codecs every router binds and answers through: the app's httpnegotiation.CodecGroup under fx, where httpnegotiation.Module plugs in JSON and text. A nil codec is left out; two of equal order with overlapping claims fail every build with httpnegotiation.ErrDuplicateMediaType. |
| ProviderParams.Extractors | The extractors whose members every router adds to every problem it renders: the app's httpproblem.ExtractorGroup under fx. A nil extractor is left out. |
| ProviderParams.Validators | The validators every router's c.Validate and c.ValidateCtx run, each on the values it supports: the app's httpvalidation.ValidatorGroup under fx, where httpvalidation.Module plugs in the struct validator with the app's rules. A nil validator is left out. |
| NewProvider | Returns a Provider whose routers log through ProviderParams.Logger, negotiate through ProviderParams.Codecs, render problems with ProviderParams.Extractors' members and validate with ProviderParams.Validators. |
| Spec | What a router is built from: the operator's Config beside the developer's Settings. A ProvideServer constructor returns one, and the Provider takes one. |
| Spec.Config | The router's operator config, as configloader loads it. |
| Settings | A router's developer settings, embedded in its Spec: httpserver's Settings, embedded, and the fields described under Configuration. Each zero means its default. |
| Settings.Settings | The server's httpserver.Settings: its timeouts, drain delay, TLS reload interval and unencrypted HTTP/2. |
| CORSSettings | The router's cross-origin settings: AllowMethods, AllowHeaders, AllowCredentials, ExposeHeaders and MaxAge, used when the Config enables CORS. |
| CSRFSettings | The router's CSRF settings: Enabled, TokenLength, TokenLookup, ContextKey, CookieName, CookiePath, CookieMaxAge, CookieHTTPOnly and CookieSameSite, checked only when enabled. |
| Config | A router's operator config, its server's among them. |
| Config.Config | The server's httpserver.Config, squashed into the router's block. |
| Config.Validate | Returns the server's problems, the CSRF trusted origins' and, only when enabled, the CORS settings', each under its config key. configvalidator calls it only once every validate tag passed. |
| CORSConfig | A router's cross-origin operator config, cors.enabled and cors.allow_origins, used only when enabled. |
| CORSConfig.Validate | Returns ErrCORSNoOrigins or ErrInvalidOrigin under allow_origins, checking the settings as if enabled. |
| CSRFConfig | A router's CSRF operator config: cookie_domain, cookie_secure and trusted_origins. |
| CSRFConfig.Validate | Returns ErrInvalidOrigin under trusted_origins for a malformed trusted origin, whether or not CSRF is enabled. |
| DefaultBodyLimit | 1 MiB, a configsize.Bytes, used when Settings.BodyLimit is zero. |
| DefaultContextTimeout | 2.5s, used when Settings.ContextTimeout is zero. |
| ErrCORSNoOrigins | Enabled CORS allowing no origin. |
| ErrCORSWildcardCredentials | Enabled CORS allowing the * origin while Settings.CORS.AllowCredentials is set, which Echo refuses. Fails the router's build under Settings.CORS.AllowCredentials. |
| ErrInvalidOrigin | An origin in enabled CORS, or a CSRF trusted origin, without a scheme or host, or with a path, query or fragment, which Echo refuses. CORS also allows *; a CSRF trusted origin can't be *. Carries the origin. |
| ErrCSRFInvalidSameSite | Enabled CSRF settings with a CookieSameSite other than default, lax, strict or none. Carries the value. |
| ErrCSRFSameSiteNoneRequiresSecure | Enabled CSRF settings pairing CookieSameSite none with a cookie csrf.cookie_secure doesn't mark Secure. |
| ErrCSRFInvalidTokenLookup | Enabled CSRF settings whose TokenLookup isn't a list of header, query, form or param sources with names. Carries the entry. |
| ErrRouteRegistration | A handler panicked while registering its routes, as Echo does for a second route with the same method and path, or a malformed one. Names the handler's type and wraps the panic; ProvideServer adds the server's name. |
| ErrInvalidPrefix | A Mount prefix that's empty, doesn't start with / or ends with /. Fails the build wrapped in ErrRouteRegistration. Carries the prefix. |
| ErrInvalidName | A ProvideServer name that's empty or holds a character other than a lowercase letter, a digit, - or _. Carries the name. fxwiring's sentinel, so it also matches another module's invalid name. |
| ErrInvalidBuild | A ProvideServer constructor that doesn't return a Spec, optionally followed by an error, such as one returning the Config. Fails startup in every command, naming the server and the types. fxwiring's sentinel. |

### httprouter/pagination

| Name | Description |
|------|-------------|
| Pages | One endpoint's paging settings, built once in the handler's constructor: Keyring, DefaultSize and MaxSize. Its methods answer the endpoint's requests. Each panics, naming itself, before resolving the page when DefaultSize is below 1 or MaxSize is below DefaultSize, and Cursor when Keyring is nil; the router renders the panic as a 500. |
| Pages.Keyring | The app's *crypt.Keyring, which signs and verifies the cursors, read only by Cursor. Offset endpoints leave it unset. |
| Pages.DefaultSize | The page size of a request that sends no per_page. |
| Pages.MaxSize | The largest per_page a request may send; a larger one is httppagination's 422 validation_failed problem. |
| Pages.Offset | Answers an offset request with a total: resolves the bound OffsetQuery, runs the count, then the list for the page, skipping the list when the page starts at or past the count, and responds 200 with the page's body and headers through httpnegotiation.Respond. |
| Pages.Simple | Answers an offset request without a total: resolves the bound OffsetQuery and runs the list, which binds Page.FetchSize as its limit, reporting a next page when the extra row comes back. Responds as Offset does. |
| Pages.Cursor | Answers a keyset request: resolves the bound CursorQuery with Pages.Keyring, runs the fetch, which binds CursorPage.FetchSize and returns a backward page in reverse sort order, builds the neighbouring cursors with the key function, and responds as Offset does, the rows in forward order. |
| Option | Sets the response body a Pages method builds from the page's rows. Without one the body is the rows; given several, the last applies. |
| Body | An Option whose body is what a function builds from the page's rows, such as a proto list message. |
| Map | An Option whose body is the page's rows, each mapped by a function, in order; an empty page encodes as an empty list. |

Every Pages method returns the errors it meets unchanged: resolving the page (a per_page above the cap, an invalid cursor), the handler's queries, building the cursors and responding. One before responding writes no pagination headers; a failure in Respond, such as a 406, keeps them.

### httprouter/precognition

| Name | Description |
|------|-------------|
| For | Route middleware answering precognitive requests for a route whose handler binds into the type it names, given without its pointer. A request sending Precognition: true is bound into a new value of the type and validated through the router's binder and validators, then answered with Precognition: true and without calling the rest of the chain: a 204 with Precognition-Success: true when it's valid, and otherwise the binding error, a validator's own fault, or the validation failure with only the entries Precognition-Validate-Only lists. Any other request goes on with its body unread. Every response passing through lists Precognition in Vary, beside the handler's own values, appended when its status is written; when the response doesn't unwrap to an echo.Response, it's added before the handler runs, and a handler setting Vary with Header().Set erases it. Panics for a pointer type, naming it, which fails the router's build with ErrRouteRegistration. List it last among a route's middleware. |
| Requested | Reports whether a request asks for precognition, its Precognition header being exactly true, for middleware before the route's, such as a rate limiter's key function. |
| IsPrecognitive | Reports whether a context belongs to a precognitive validation: true in the rules For's validation runs, and false in every other validation, the handler's included. |
| ErrInvalidValidateOnly | A Precognition-Validate-Only pattern that isn't a dot or bracket path, such as one with an empty segment or an unclosed bracket. Renders as a 400 problem with code invalid_validate_only, its detail naming the pattern, and nothing is validated. |

## Usage

Every router handles requests the same way, whatever its handlers:

1. A trailing slash is removed before routing, so GET /users/ reaches GET /users.
2. The request's span is named after the matched route, and the error the rest of the chain returns is recorded on it, and logged when it renders as a 5xx (see [Logging](#logging)). The route is reported, with its path values, to httpserver's [requestinfo](../httpserver/README.md#what-a-request-was) when middleware such as [http/httpaccesslog](../httpaccesslog/README.md) asks for it.
3. A panic is recovered, logged with its stack and rendered as a 500; http.ErrAbortHandler still aborts the response.
4. CORS, when enabled, before CSRF, so a preflight is answered without a token.
5. The body limit, then CSRF, when enabled, which reads the whole body to find a token in a form.
6. The context timeout, then the route's own middleware and handler.

Errors render as RFC 9457 problem details, application/problem+json, through [http/httpproblem](../httpproblem/README.md), with the members of the app's extractors. An error shapes its problem through httpproblem's interfaces: its StatusCode() int, as Echo's and httpnegotiation's errors carry, and its own title, detail, type, code, instance and extension members. Every problem carries code, the error's own or the status's text in snake_case, and instance, the error's own or the request's escaped path; response bodies gain both from 0.5.0. Echo's errors render as before: an *echo.ProblemError, or the problem a ProblemErrorer returns, keeps its members, with a nil problem rendering as a 500; an *echo.HTTPError renders with its status and its message as the detail, while the error it wraps contributes the rest, its detail too when the message is empty. Any other error without a status is a 500 whose detail doesn't reveal its message. An error's response headers, httpproblem's Headerer, are written from the chain the handler returned, so they stay when that chain holds an Echo error the router adapts: from 0.12.0, a Headerer around an *echo.HTTPError built with a message, an *echo.ProblemError or a ProblemErrorer keeps its headers. The span's status follows the status rendered. c.RealIP() follows the server's [trusted_proxies](../httpserver/README.md#trusted_proxies): it's the client IP httpserver resolves through them, and the remote address's host when the server trusts nothing or the router is served outside httpserver.

### Binding

c.Bind binds through [http/httpnegotiation](../httpnegotiation/README.md). A body a codec claims is decoded through its media type's chain after the path values, and after the query values only for GET, DELETE, HEAD and QUERY, as Echo orders them. Into a map, those values go in only when its elements can hold a string or a list of strings: a `map[string]bool` gets the body alone, as from Echo. Every other request goes to Echo's DefaultBinder whole, so urlencoded and multipart forms, application/xml and any body no codec claims bind exactly as Echo binds them. With httpnegotiation.Module listed, a JSON body decodes through the app's codecs, not e.JSONSerializer, so a decoration that swaps the serializer changes c.JSON responses but not binding; without it, JSON is unclaimed and Echo binds it.

| Body, with httpnegotiation.Module listed | Result |
|------------------------------------------|--------|
| application/json, malformed | 400 problem with code malformed_body, without the decoder's message |
| A claimed type every claiming codec declines for the target | 415 problem with code unsupported_media_type and a supported member |
| text/*, into a target with a body field | The body field holds it |
| text/*, text/xml included, without a body field | 415 problem |
| application/xml | Bound into xml-tagged fields by Echo |
| urlencoded or multipart | Bound into form-tagged fields by Echo; files through c.FormFile |

From 0.7.0, a text/xml body into a target without a body field is a 415 rather than Echo's XML binding; send application/xml for that. Routers have no JSON codec or struct validator of their own: list httpnegotiation.Module and httpvalidation.Module.

```go
type createOrderRequest struct {
	TenantID string `param:"tenant"`
	Name     string `json:"name"`
}

func (h *OrdersHandler) create(c *echo.Context) error {
	var req createOrderRequest
	if err := c.Bind(&req); err != nil {
		return err
	}
	// ...
}
```

### Responding

httpnegotiation.Respond(c, status, v) answers in the codec best matching the request's Accept header, among the router's codecs able to encode v, and the first such codec in chain order for no Accept, */* or a browser's header: protobuf for a proto message with protobuf.Module listed, JSON for a plain struct. An Accept matching none renders as a 406 problem with code not_acceptable, a router without codecs as a 500 problem, and an encoding failure as a 500 problem, with nothing written first. c.JSON and the other Echo writers still write what they're told.

```go
return httpnegotiation.Respond(c, http.StatusCreated, order)
```

List [httpnegotiation.Module](../httpnegotiation/README.md#with-fx) once, plus httpnegotiation/protobuf.Module for a proto app, and every router binds and answers through them. The router puts its negotiator on each request's context; a handler that replaces the request's context with one not derived from it loses it, and Respond fails with a 500.

### Validation

Handlers validate explicitly, after binding: c.Bind never validates. c.Validate(v) and c.ValidateCtx(v) check v through [http/httpvalidation](../httpvalidation/README.md): every validator in the app's group that supports v, the struct validator from httpvalidation.Module with the app's rules among them, and others such as [httpvalidation/protobuf.Module](../httpvalidation/README.md#with-fx)'s, their failures merged in path order. Without httpvalidation.Module, validate tags go unchecked, silently. Use c.ValidateCtx when a rule reads the request's context; c.Validate hands rules none. A failure renders as a 422 problem with code validation_failed and an errors member of path entries, each naming its field by path (["items", 1, "qty"]) beside in, rule and param, and leaving the path out for a rule on the value as a whole; a validator's own fault renders as a 500. From 0.6.0, c.Validate validates; before, every router answered it with Echo's ErrValidatorNotRegistered, a 500.

```go
var req CreateOrder
if err := c.Bind(&req); err != nil {
	return err
}

if err := c.ValidateCtx(&req); err != nil {
	return err
}
```

A tag no rule registers panics when a struct carrying it is validated, which Recover turns into a 500.

### Pagination

The pagination package cuts a list handler to its bind, its validate, its queries and one call. Embed [http/httppagination](../httppagination/README.md)'s OffsetQuery or CursorQuery in the request struct, bind and validate it as any request, then call Offset, Simple or Cursor last on the endpoint's Pages. The method resolves the page, runs the queries, writes the Link and Pagination-* headers and responds 200 through httpnegotiation.Respond; errors return unchanged and render as problems. List the pagination headers in the router's Settings.CORS.ExposeHeaders for browsers on another origin.

A Simple list and a Cursor fetch bind FetchSize, one more than the page size, as their limit, not Limit: the extra row is how the method knows another page follows, and binding Limit never shows a next page. An Offset list binds Limit and Offset.

A cursor handler takes the app's [crypt](../../crypt/README.md) keyring in its constructor, and switches on the page's key and direction to pick the first, after or before query:

```go
type OrdersHandler struct {
	q     *db.Queries
	pages pagination.Pages
}

func NewOrdersHandler(q *db.Queries, keyring *crypt.Keyring) *OrdersHandler {
	return &OrdersHandler{q: q, pages: pagination.Pages{Keyring: keyring, DefaultSize: 20, MaxSize: 100}}
}

type orderKey struct {
	CreatedAt time.Time `json:"created_at"`
	ID        uuid.UUID `json:"id"`
}

type listOrdersRequest struct {
	httppagination.CursorQuery

	Status string `query:"status" validate:"required,oneof=open closed"`
}

func (h *OrdersHandler) list(c *echo.Context) error {
	var req listOrdersRequest
	if err := c.Bind(&req); err != nil {
		return err
	}

	if err := c.ValidateCtx(&req); err != nil {
		return err
	}

	fetch := func(ctx context.Context, page httppagination.CursorPage[orderKey]) ([]db.Order, error) {
		lim := int32(page.FetchSize())
		key, after := page.Key()

		switch {
		case !after:
			return h.q.ListOrdersFirst(ctx, db.ListOrdersFirstParams{Status: req.Status, Lim: lim})
		case page.Backward():
			return h.q.ListOrdersBefore(ctx, db.ListOrdersBeforeParams{Status: req.Status, CreatedAt: key.CreatedAt, ID: key.ID, Lim: lim})
		default:
			return h.q.ListOrdersAfter(ctx, db.ListOrdersAfterParams{Status: req.Status, CreatedAt: key.CreatedAt, ID: key.ID, Lim: lim})
		}
	}

	return h.pages.Cursor(c, req.CursorQuery, fetch, orderKeyOf, pagination.Map(toOrderResponse))
}

func orderKeyOf(o db.Order) orderKey {
	return orderKey{CreatedAt: o.CreatedAt, ID: o.ID}
}
```

An offset handler leaves the keyring unset and passes a count and a list; the list doesn't run for a page past the last:

```go
type listCustomersRequest struct {
	httppagination.OffsetQuery
}

func (h *CustomersHandler) list(c *echo.Context) error {
	var req listCustomersRequest
	if err := c.Bind(&req); err != nil {
		return err
	}

	if err := c.ValidateCtx(&req); err != nil {
		return err
	}

	count := func(ctx context.Context) (int, error) {
		n, err := h.q.CountCustomers(ctx)

		return int(n), err
	}

	list := func(ctx context.Context, page httppagination.Page) ([]db.Customer, error) {
		return h.q.ListCustomers(ctx, db.ListCustomersParams{Lim: int32(page.Limit()), Off: int64(page.Offset())})
	}

	return pagination.Pages{DefaultSize: 20, MaxSize: 100}.Offset(c, req.OffsetQuery, count, list)
}
```

A proto body's top level must be a message, so a proto endpoint builds its list message from the whole page with Body rather than mapping rows one by one with Map:

```go
return h.pages.Cursor(c, req.CursorQuery, fetch, orderKeyOf,
	pagination.Body(func(rows []db.Order) *pb.ListOrdersResponse {
		return &pb.ListOrdersResponse{Orders: toOrderMessages(rows)}
	}),
)
```

Without an option the body is the rows as they are; given several, the last applies. A handler that needs another status or extra headers writes the steps itself with httppagination.

### Precognition

A form can ask the server to validate what the user has entered so far, with no second copy of the rules in the frontend, through the protocol of [Laravel's Precognition](https://laravel.com/docs/precognition). The precognition package's For is route middleware naming the type the route's handler binds into: a request sending `Precognition: true` is bound and validated as the handler would bind and validate it, through the router's binder and validators, and answered without running the handler. Any other request reaches the handler with its body unread, so each request is decoded once.

```go
func (h *OrdersHandler) Register(g *echo.Group) {
	g.POST("/orders", h.create, h.limiter.Middleware(formKey), precognition.For[CreateOrder]())
}

func (h *OrdersHandler) create(c *echo.Context) error {
	var req CreateOrder
	if err := c.Bind(&req); err != nil {
		return err
	}

	if err := c.ValidateCtx(&req); err != nil {
		return err
	}

	// The action: a precognitive request never gets here.
}
```

List For last among the route's middleware: it never calls the rest of the chain for a precognitive request, so a limiter or an authorisation check listed after it would silently stop applying to precognitive requests. The router's own middleware and the group's, such as authentication and CSRF, run before it, as Laravel runs every middleware, so an unauthenticated client can't probe the rules. The type is named twice, on the route and in the handler, and a route test sending a precognitive request catches the two drifting apart. Give For the type, not a pointer to it: For[*CreateOrder] fails the router's build. A proto request is given as its message type, For[acmev1.CreateOrderRequest].

| Request | Response |
|---------|----------|
| No Precognition header, or anything but exactly true | The handler's |
| Precognition: true, valid | 204 with no body and Precognition-Success: true |
| Precognition: true, invalid | httpvalidation's 422 problem with code validation_failed |
| Precognition: true, a body that won't bind | The binder's 400 or 415 problem |
| Precognition: true, a malformed Validate-Only pattern | 400 problem with code invalid_validate_only, naming the pattern |
| Precognition: true, a validator's own fault | 500 problem |

Every response For answers carries `Precognition: true`, which Laravel's client checks for, and every response passing through For lists Precognition in Vary, beside the handler's own values, unless the response doesn't unwrap to an echo.Response and the handler sets Vary with Header().Set. The 422 is the one every handler renders, not Laravel's errors body, so a form maps the entries by path itself.

Precognition-Validate-Only, a comma-separated list of field patterns in dot or bracket syntax (items.0.qty, items[0].qty, labels[app.kubernetes.io/name]), limits the answer to the entries whose path a pattern matches: one of the same length, segment by segment, `*` matching any one segment. A whole `*` segment is always the wildcard, so, as in Laravel, a pattern can't name a map key that is literally `*`: labels[*] matches every key. items.*.qty matches every line's qty, and items alone matches none of them; an entry without a path matches nothing. Filtering happens after validation, so every rule still runs. An empty header filters everything out and answers the 204, as Laravel does, and a pattern that isn't a path is the client's 400.

A rule with a costly lookup can skip it during a precognitive validation, and run it when the form is submitted:

```go
httpvalidation.ProvideRule(func(skus *catalog.SKUs) httpvalidation.Rule {
	return httpvalidation.FieldRule("sku", func(ctx context.Context, fl validator.FieldLevel) bool {
		if precognition.IsPrecognitive(ctx) {
			return true
		}

		return skus.Exists(ctx, fl.Field().String())
	})
})
```

A precognitive request counts against a limiter listed before For like any other. Middleware before the route's runs before For marks anything, so a limiter's key function reads the request with Requested to give precognitive requests buckets of their own:

```go
formKey := func(ctx context.Context, r *http.Request) string {
	key := httpratelimit.ByClientIP(ctx, r)
	if key != "" && precognition.Requested(r) {
		return "precognition:" + key
	}

	return key
}
```

Middleware before For runs on every precognitive request, once per field the user edits, so its side effects, such as a counter, an audit record or a limiter's token, happen for each; such middleware can check Requested to skip them or count them apart. A response that middleware answers itself, such as authentication's 401, CSRF's 403 or a limiter's 429, carries no `Precognition: true`, and Laravel's client throws on it rather than calling its handler for the status, so the frontend handles those statuses itself.

A frontend on another origin reads the headers only through CORS. List Precognition and Precognition-Success in the router's Settings.CORS.ExposeHeaders, or Laravel's client throws "Did not receive a Precognition response", an error that doesn't point at CORS. A router that sets Settings.CORS.AllowHeaders lists Precognition and Precognition-Validate-Only there too; left empty, it echoes the headers the preflight asks for. For changes no CORS setting.

```go
Settings: httprouter.Settings{
	CORS: httprouter.CORSSettings{
		ExposeHeaders: []string{"Precognition", "Precognition-Success"},
		AllowHeaders:  []string{"Content-Type", "Precognition", "Precognition-Validate-Only"},
	},
},
```

A body that won't decode into the request type is the binder's 400 malformed_body for the whole form, naming no field, so nothing validates until every typed input decodes. An empty number input sending "" for an int field fails the whole form that way; Laravel validates raw strings, so there it's one field's failure. Send null for an empty typed input or leave it out of the body, or bind such inputs into string fields and validate them as numbers. Files aren't checked: a multipart body binds as Echo binds it, and Laravel's client leaves files out of precognitive requests.

### Standalone

Build a router through a Provider and serve it with anything that takes an `http.Handler`:

```go
type pingHandler struct{}

func (pingHandler) Register(g *echo.Group) {
	g.GET("/ping", func(c *echo.Context) error {
		return c.String(http.StatusOK, "pong")
	})
}

p := httprouter.NewProvider(httprouter.ProviderParams{
	Logger:     logger,
	Codecs:     []httpnegotiation.Codec{httpnegotiation.JSON{}, httpnegotiation.Text{}, protobuf.Codec{}, protobuf.JSONCodec{}},
	Extractors: []httpproblem.Extractor{traceID},
	Validators: []httpvalidation.Validator{structValidator}, // httpvalidation.NewStructValidator(skuRule)
})

e, err := p(httprouter.Spec{}, []httprouter.Handler{pingHandler{}}, httprouter.WithName("api"))
if err != nil {
	return err
}

srv := httptest.NewServer(e)
defer srv.Close()
```

### With fx

`ProvideServer` declares a server, its spec and its routes in one place. The server is httpserver's: list `httpserver.ProvideRunner` in the commands that serve it, and wire auth and other middleware that wraps the whole router through `httpserver.ProvideMiddleware`:

```go
package api

// Config is the API server's operator config: its router's.
type Config struct {
	httprouter.Config `mapstructure:",squash"`

	Debug bool `mapstructure:"debug"`
}

var Module = fx.Module("api",
	httprouter.ProvideServer("api",
		func(c Config) httprouter.Spec {
			return httprouter.Spec{
				Config: c.Config,
				Settings: httprouter.Settings{
					Settings:  httpserver.Settings{DrainDelay: 5 * time.Second},
					BodyLimit: 10 * configsize.MiB,
				},
			}
		},
		NewUsersHandler,
		NewDebugHandler,
	),
)
```

```go
app := kernel.New(kernel.Options{
	// ...
	Shared: fx.Options(
		httpserver.Module, httprouter.Module,
		httpnegotiation.Module, httpvalidation.Module,
		api.Module,
	),
})

cmd.AddCommand(app.Command("serve", "Serve the API", httpserver.ProvideRunner("api")))
```

```toml
[api]
port = 8080

[api.cors]
enabled = true
allow_origins = ["https://app.example.com"]
```

With httpserver 0.8.0 or later there's no tracing to wire: httpserver instruments every server when the app has telemetry (see its [Instrumentation](../httpserver/README.md#instrumentation)). An app on an older httpserver keeps its own otelhttp middleware until it upgrades. It starts the span and the router names it, so a request to /users/42 shows up as GET /users/:id with http.route set. The route reaches the HTTP server metrics too, through otelhttp's labeler, whether or not the span is sampled. With httpserver 0.8.0 or later, set `public_endpoint` in the router's Config on a server facing clients you don't control, so it starts its own traces and drops the callers' baggage. A 5xx sets the span's status to error; a 4xx records the error without it. The status is the one the client gets: a response already sent stays at its status whatever the handler returns afterwards.

#### Handlers

Each handler registers on a group of its own, with no prefix. Middleware it adds with `g.Use` runs only on the routes it registers on that group afterwards, never on another handler's routes or on unknown paths, so call `Use` before adding the routes it should cover. A handler can't change the server's middleware stack, error rendering or client IP. Return `echo.NewHTTPError` or an `*echo.ProblemError` for a failure the client should see:

```go
type UsersHandler struct {
	store *Store
	auth  echo.MiddlewareFunc
}

func NewUsersHandler(store *Store, auth *Auth) *UsersHandler {
	return &UsersHandler{store: store, auth: auth.Middleware()}
}

func (h *UsersHandler) Register(g *echo.Group) {
	v1 := g.Group("/v1")
	v1.Use(h.auth)

	v1.GET("/users/:id", h.get)
}

func (h *UsersHandler) get(c *echo.Context) error {
	u, err := h.store.User(c.Request().Context(), c.Param("id"))
	if errors.Is(err, ErrNotFound) {
		return echo.NewHTTPError(http.StatusNotFound, "no such user")
	}

	if err != nil {
		return err
	}

	return c.JSON(http.StatusOK, u)
}
```

A constructor whose routes depend on a condition known only when the server is built returns nil to leave them out. It has to return the `Handler` interface for that, or a nil pointer:

```go
func NewDebugHandler(c Config) httprouter.Handler {
	if !c.Debug {
		return nil
	}

	return debugHandler{}
}
```

Two handlers registering the same method and path fail startup with `ErrRouteRegistration`, naming the server and one of the handlers, rather than letting one silently win. A handler constructor listed for two servers builds an instance for each.

`Mount` lists a net/http handler with the others, under a prefix it strips, such as the standard library's profiler on an internal server:

```go
httprouter.ProvideServer("internal",
	func(c Config) httprouter.Spec { return httprouter.Spec{Config: c.Config} },
	func() httprouter.Handler {
		mux := http.NewServeMux()
		mux.HandleFunc("/pprof/profile", pprof.Profile)
		mux.HandleFunc("/pprof/trace", pprof.Trace)
		mux.Handle("/pprof/heap", pprof.Handler("heap"))

		return httprouter.Mount("/debug", mux)
	},
)
```

The mounted handler sees `/pprof/profile`, not `/debug/pprof/profile`, so a handler that reads its own path from the request, such as `pprof.Index`, has to expect the stripped one.

The prefix is required, starts with `/` and doesn't end with one. A net/http handler doesn't say which paths it serves, so a mount takes every path under its prefix; at the root it would take every unknown path from the router, answering with net/http's plain 404 rather than the router's problem. The bare prefix, `/debug` or `/debug/` once the trailing slash is removed, isn't under it and gets the router's 404. For a handful of net/http handlers at exact paths, `RegisterFunc` registers them with `echo.WrapHandler`:

```go
func(h *httphealth.Handler) httprouter.Handler {
	return httprouter.RegisterFunc(func(g *echo.Group) {
		g.GET("/healthz", echo.WrapHandler(h.Liveness()))
		g.GET("/readyz", echo.WrapHandler(h.Readiness()))
	})
}
```

Configure CORS in the router's `cors` block and its Settings.CORS rather than with Echo's CORS middleware on a handler's group: group middleware doesn't run on unmatched paths, so a per-group CORS middleware doesn't answer preflights for paths the group doesn't route.

#### Decorating the Provider

Every router `ProvideServer` builds goes through the Provider, so an `fx.Decorate` of the Provider at the app's root reaches them all and can change the `*echo.Echo`, such as adding middleware to every router. Pass the build's options on, or the router loses its name on its records:

```go
fx.Decorate(func(p httprouter.Provider, m *Metrics) httprouter.Provider {
	return func(spec httprouter.Spec, hs []httprouter.Handler, opts ...httprouter.Option) (*echo.Echo, error) {
		e, err := p(spec, hs, opts...)
		if err != nil {
			return nil, err
		}

		e.Use(m.Echo())

		return e, nil
	}
})
```

Middleware a decoration adds runs innermost: after CORS, the body limit, CSRF and the context timeout, just before the route's own middleware, and inside the panic recovery and the span reporting, so its panics are recovered, logged and rendered like a handler's. Middleware that has to see a request before CORS or CSRF, such as auth that must check a preflight, belongs in `httpserver.ProvideMiddleware` instead.

#### Logging

A request that fails on the server's side gets one record at Error, whether or not it's traced. It goes through the app's `*slog.Logger` with the request's context, and carries the server's name as `server`, the `method`, and the matched route's template as `route`, left out when no route matched. It's one of:

- `http request failed`, for an error the rest of the chain returns that renders as a 5xx, one a handler answers on purpose, such as a 503, included. It adds the `status` the client received and the error's text as `error`. An error returned after the response was sent is logged when it would have rendered as a 5xx, so a `status` of 200 means the client got a response that was cut short or wrong.
- `http handler panicked`, for a recovered panic, whatever status it renders with. It adds the panic as `error` and the goroutine's stack as `stack`.

An error that renders as a 4xx isn't logged, and neither is one the client's disconnect causes: once the request's context is cancelled, an error matching `context.Canceled`, or any error returned after the response was sent, such as a stream's failed write. Any other failure is logged even when the client has gone, and so is an error matching `os.ErrDeadlineExceeded`, which is the server's own read or write timeout. Requests the server cuts when `shutdown_timeout` passes look like disconnects, so they aren't logged one by one; httpserver's ErrShutdownTimeout reports the cut. A span that records has every error, logged or not.

A handler that streams should return its failed write's error rather than its context's, and one that reads a body its failed read's. Over HTTP/1.1, a write past the server's write timeout, or a read past its read timeout, cancels the request's context just as a disconnect does, and only the write's or the read's error says which it was: return the context's, and a request the server cut goes unlogged. An upstream call made with the request's context, such as one forwarding the body, can return the context's error in place of the read's.

A handler that hijacks its connection, as a WebSocket's does, should return nil once it has. The router can't see a hijack, so an error returned after one looks like a failure with nothing sent yet: the read that fails when the client leaves would be logged, with a `status` of 500 the client never received.

The error's text is logged as it is, so an error wrapping an upstream URL, such as a `*url.Error` with a token in its query, should mask it.

The router logs nothing else per request. The server's spans cover the rest, and [http/httpaccesslog](../httpaccesslog/README.md) logs a line for each request on the servers you add it to, with the route the router reports to `requestinfo`: the matched route's template and its path values, before the rest of the chain runs. A request that matches no route, a method not allowed included, reports none.

## Test Helpers

[testing/httproutertest](../../testing/httproutertest/README.md) serves a server's production handler in-process for handler tests, built from the modules the app's main lists, the server's module among them: the router with the app's codecs, validators and problem rendering, wrapped in the server's httpserver middleware, with no socket bound. Requests and responses go through the app's own codecs, and problems and validation failures read back as the app renders them. [docs/http.md](../../docs/http.md#httproutertest-handler-tests-on-the-apps-own-wiring) says why it captures the handler rather than rebuilding it.

```go
env := httproutertest.New(t, "public",
	httpserver.Module, httprouter.Module, httpnegotiation.Module, httpvalidation.Module,
	public.Module, fx.Supply(public.Config{}), fx.Supply(fx.Annotate(&fakeStore{}, fx.As(new(sites.Store)))),
)

rec := env.Do(t, http.MethodPost, "/sites", CreateSite{Domain: "a.test"})
```
