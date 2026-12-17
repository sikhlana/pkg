package httpopenapi

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/labstack/echo/v5"
)

// openAPIVersion is the OpenAPI version the document is written in.
const openAPIVersion = "3.1.0"

// Register serves the document on g for GET and HEAD at the Settings' path, with the Settings' middleware only. Listing
// the Document as one of a router's handlers is how it's served; ProvideServer does so itself.
//
// The document is assembled once, on its first request, from every route the router serves whose method OpenAPI has
// a field for and whose path has no match-any "*", other than its own two: a route recorded through On with its
// description, and any other with its method, path, path parameters and the default problem response. Two routes
// whose paths differ only in their parameters' names fail the assembly with ErrConflictingPaths. Every later request
// gets the same bytes with an ETag, conditional and range requests answered as net/http answers them for a file. A
// document that fails to assemble is logged once, and every request for it gets a 500 problem.
func (d *Document) Register(g *echo.Group) {
	g.GET(d.spec.path(), d.serve, d.spec.Middleware...)
	g.HEAD(d.spec.path(), d.serve, d.spec.Middleware...)
}

// serve answers a request for the document, assembling it on the first.
func (d *Document) serve(c *echo.Context) error {
	d.once.Do(func() {
		d.body, d.err = d.assemble(c.Echo().Router().Routes())

		if d.err != nil {
			d.logger.Error("assembling openapi document", slog.String("error", d.err.Error()))

			return
		}

		sum := sha256.Sum256(d.body)
		d.etag = `"` + hex.EncodeToString(sum[:16]) + `"`
	})

	if d.err != nil {
		return d.err
	}

	h := c.Response().Header()
	h.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	h.Set("ETag", d.etag)

	http.ServeContent(c.Response(), c.Request(), "", time.Time{}, bytes.NewReader(d.body))

	return nil
}

// assemble returns the encoded document of routes.
func (d *Document) assemble(routes echo.Routes) ([]byte, error) {
	doc := &openapi3.T{
		OpenAPI: openAPIVersion,
		Info: &openapi3.Info{
			Title:       d.spec.Title,
			Version:     d.spec.version(),
			Description: d.spec.Description,
		},
		Paths:      openapi3.NewPaths(),
		Components: &openapi3.Components{Schemas: d.components(), SecuritySchemes: d.securitySchemes()},
	}

	for _, u := range d.spec.Config.ServerURLs {
		doc.Servers = append(doc.Servers, &openapi3.Server{URL: u})
	}

	routes = slices.SortedFunc(slices.Values(routes), func(a, b echo.RouteInfo) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Method, b.Method))
	})

	used := map[string]bool{}

	for id := range d.explicit {
		used[id] = true
	}

	own := template(d.spec.path(), nil)
	shapes := map[string]echo.RouteInfo{}

	for _, r := range routes {
		path := template(r.Path, r.Parameters)

		if !representable(r.Method, r.Path) ||
			path == own && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			continue
		}

		if other, taken := shapes[shape(path)]; taken && template(other.Path, other.Parameters) != path {
			return nil, fmt.Errorf("%w: %s and %s", ErrConflictingPaths,
				routeKey(other.Method, other.Path), routeKey(r.Method, r.Path))
		}

		shapes[shape(path)] = r

		op, ok := d.operations[routeKey(r.Method, path)]

		if !ok {
			op = &openapi3.Operation{
				Parameters: parameterRefs(pathParameters(r.Parameters)),
				Responses:  openapi3.NewResponses(),
			}
			op.Responses.Set("default", problemResponse())
		}

		if op.OperationID == "" {
			op.OperationID = derivedID(r.Method, path, used)
		}

		item := doc.Paths.Value(path)

		if item == nil {
			item = &openapi3.PathItem{}
			doc.Paths.Set(path, item)
		}

		item.SetOperation(r.Method, op)
	}

	b, err := d.encode(doc)
	if err != nil {
		return nil, fmt.Errorf("encoding document: %w", err)
	}

	return b, nil
}

// shape returns path template with its parameters' names dropped, which OpenAPI treats as the same path.
func shape(path string) string {
	var b strings.Builder

	inside := false

	for _, r := range path {
		switch {
		case r == '{':
			inside = true

			b.WriteRune(r)
		case r == '}':
			inside = false

			b.WriteRune(r)
		case !inside:
			b.WriteRune(r)
		}
	}

	return b.String()
}

// derivedID returns the operation id of a route without one: the lowercase method followed by the path's segments,
// joined with "_", braces dropped and ":" written "_", with a numeric suffix when used already has it. It adds the id to used.
func derivedID(method, path string, used map[string]bool) string {
	parts := []string{strings.ToLower(method)}

	clean := strings.NewReplacer("{", "", "}", "", ":", "_")

	for s := range strings.SplitSeq(path, "/") {
		if s = clean.Replace(s); s != "" {
			parts = append(parts, s)
		}
	}

	base := strings.Join(parts, "_")
	id := base

	for n := 2; used[id]; n++ {
		id = base + "_" + strconv.Itoa(n)
	}

	used[id] = true

	return id
}
