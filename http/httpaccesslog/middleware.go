package httpaccesslog

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"go.saifmahmud.name/pkg/http/httpserver/clientip"
	"go.saifmahmud.name/pkg/http/httpserver/requestinfo"
	"go.saifmahmud.name/pkg/url/urlmask"
)

// order places the access log outside a recovery middleware, at -1000, so it logs the 500 the client got.
const order = -2000

// Middleware logs one line for each request it passes on, once the rest of the chain has returned, with the request's
// context. It implements httpserver's OrderedMiddleware. Build one through a [Provider].
type Middleware struct {
	logger    *slog.Logger
	level     slog.Level
	minStatus int
	// show is the names the server's settings list, and masker masks by them alone.
	show   []string
	masker urlmask.Masker
}

// exchange is one request and what became of it.
type exchange struct {
	request   *http.Request
	query     string
	userAgent string
	clientIP  string
	info      *requestinfo.Info
	shown     *shown
	response  response
	duration  time.Duration
	aborted   bool
}

// Order returns -2000, outside a recovery middleware and auth, so a recovered panic and a refusal are logged as what
// the client got.
func (*Middleware) Order() int {
	return order
}

// ServeHTTP passes the request on and logs it. It passes it straight through when the logger doesn't handle the
// operator's level. A panic is logged as an aborted request, whatever its status, and carries on.
func (m *Middleware) ServeHTTP(w http.ResponseWriter, r *http.Request, next http.Handler) {
	ctx := r.Context()

	if !m.logger.Enabled(ctx, m.level) {
		next.ServeHTTP(w, r)

		return
	}

	// A context carries one Info, so a second would hide the first from the layers inside.
	info, ok := requestinfo.FromContext(ctx)

	if !ok {
		info = new(requestinfo.Info)
		ctx = requestinfo.NewContext(ctx, info)
	}

	names := new(shown)
	ctx = context.WithValue(ctx, shownKey{}, names)

	// What the client sent is read first: the copy shares its URL and headers with r, so the layers inside can change
	// them, even after this returns, when a handler has outlived its timeout.
	x := exchange{
		request:   r,
		query:     r.URL.RawQuery,
		userAgent: r.UserAgent(),
		clientIP:  clientip.FromRequest(r),
		info:      info,
		shown:     names,
		aborted:   true,
	}
	inner := r.WithContext(ctx)
	start := time.Now()

	defer func() {
		x.duration = time.Since(start)

		// otelhttp names the span, and net/http removes an upload's temporary files, through the request they passed in.
		r.Pattern, r.MultipartForm = inner.Pattern, inner.MultipartForm

		m.log(&x)
	}()

	next.ServeHTTP(x.response.watch(w), inner)

	x.aborted = false
}

// log logs x, unless its status is below the lowest one logged. An aborted request is always logged.
func (m *Middleware) log(x *exchange) {
	rpc, called := x.info.RPC()
	status := x.status(rpc)

	if !x.aborted && status < m.minStatus {
		return
	}

	route, routed := x.info.Route()
	masker := m.maskerFor(x.shown.listed(place{route: route, routed: routed}))

	attrs := make([]slog.Attr, 0, 12)
	attrs = append(attrs, slog.String("method", x.request.Method))

	if routed {
		attrs = append(attrs, slog.String("route", route.Template))

		if len(route.Values) > 0 {
			attrs = append(attrs, slog.GroupAttrs("params", params(masker, route.Values)...))
		}
	}

	if x.query != "" {
		attrs = append(attrs, slog.String("query", masker.Query(x.query)))
	}

	if called {
		attrs = append(attrs, slog.String("procedure", rpc.Procedure))
	}

	if rpc.Code != "" {
		attrs = append(attrs, slog.String("code", rpc.Code))
	}

	if status != 0 {
		attrs = append(attrs, slog.Int("status", status))
	}

	attrs = append(attrs,
		slog.Duration("duration", x.duration),
		slog.Int64("response_size", x.response.size),
		slog.String("client_ip", x.clientIP),
	)

	if x.userAgent != "" {
		attrs = append(attrs, slog.String("user_agent", x.userAgent))
	}

	if x.aborted {
		attrs = append(attrs, slog.Bool("aborted", true))
	}

	m.logger.LogAttrs(x.request.Context(), m.level, "http request", attrs...)
}

// maskerFor returns the masker of a request whose handlers listed names, which shows them beside the server's.
func (m *Middleware) maskerFor(names []string) urlmask.Masker {
	if len(names) == 0 {
		return m.masker
	}

	return urlmask.New(slices.Concat(m.show, names)...)
}

// params returns values as attributes, each masked by masker.
func params(masker urlmask.Masker, values []requestinfo.Value) []slog.Attr {
	attrs := make([]slog.Attr, len(values))

	for i, v := range values {
		attrs[i] = slog.String(v.Name, masker.Param(v.Name, v.Value))
	}

	return attrs
}

// status returns the status the caller understands: an RPC's code's HTTP equivalent once it has a code, since a failed
// gRPC call is an HTTP 200, and otherwise the one sent. net/http sends a 200 for a handler that returned without one, and
// nothing for one that aborted, whose status is 0.
func (x *exchange) status(rpc requestinfo.RPC) int {
	switch {
	case rpc.Code != "":
		return rpc.Status
	case x.response.status == 0 && !x.aborted:
		return http.StatusOK
	default:
		return x.response.status
	}
}
