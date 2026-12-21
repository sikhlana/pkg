package httpopenapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"sync"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/labstack/echo/v5"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httpproblem"
)

// Document is one router's OpenAPI document. Its handlers record routes into it through On while the router is
// built, and it serves itself on that router as an httprouter.Handler. Recording happens at startup, from one
// goroutine; serving is safe for concurrent use.
type Document struct {
	spec       Spec
	logger     *slog.Logger
	codecs     []httpnegotiation.Codec
	schemas    *schemas
	operations map[string]*openapi3.Operation
	explicit   map[string]string
	security   map[string]*securityScheme
	encode     func(v any) ([]byte, error)

	once sync.Once
	body []byte
	etag string
	err  error
}

// Params is New's input.
type Params struct {
	// Spec is what the document is built from: the operator's [Config] and the developer's [Settings].
	Spec Spec

	// Codecs are the codecs the router binds and answers through, which the bodies' media types come from: the
	// app's httpnegotiation.CodecGroup under fx. A nil codec is left out.
	Codecs []httpnegotiation.Codec

	// Sources describe the types the core can't, such as proto messages: the app's SchemaGroup under fx. A nil source
	// is left out.
	Sources []SchemaSource

	// Logger receives the one record of a document that fails to assemble. Nil discards it.
	Logger *slog.Logger
}

// New returns an empty Document for p.Spec. Pass it to the router's Provider as one of its handlers, so the document
// is served, and record routes through On in the other handlers' Register.
func New(p Params) *Document {
	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	var codecs []httpnegotiation.Codec

	for _, c := range p.Codecs {
		if !isNil(c) {
			codecs = append(codecs, c)
		}
	}

	var describers []Describer

	for _, s := range p.Sources {
		if isNil(s) {
			continue
		}

		if d := s.ForDocument(); !isNil(d) {
			describers = append(describers, d)
		}
	}

	return &Document{
		spec:       p.Spec,
		logger:     logger,
		codecs:     codecs,
		schemas:    newSchemas(describers),
		operations: map[string]*openapi3.Operation{},
		explicit:   map[string]string{},
		security:   map[string]*securityScheme{},
		encode:     json.Marshal,
	}
}

// On returns a recording Group over g, with opts as defaults for every route it records. A nil option is skipped.
// Given Guarded options, the Group records through an Echo subgroup of g carrying each guard's middleware, in order,
// and leaves g itself unchanged.
func (d *Document) On(g *echo.Group, opts ...GroupOption) *Group {
	group := &Group{doc: d, group: g}

	for _, o := range opts {
		if o != nil {
			o.applyGroup(group)
		}
	}

	return group
}

// record describes the route Echo registered as info, as r says, failing when a type can't be described or the
// operation id is taken.
func (d *Document) record(info echo.RouteInfo, r route) error {
	key := routeKey(info.Method, info.Path)
	d.schemas.route = key

	if r.operationID != "" {
		if other, taken := d.explicit[r.operationID]; taken {
			return fmt.Errorf("%w: %q for %s and %s", ErrDuplicateOperationID, r.operationID, other, key)
		}
	}

	op := &openapi3.Operation{
		Summary:     r.summary,
		Description: r.description,
		OperationID: r.operationID,
		Tags:        r.tags,
		Responses:   openapi3.NewResponsesWithCapacity(len(r.responses) + 2),
	}

	path := template(info.Path, info.Parameters)
	parameters := pathParameters(info.Parameters)

	if r.accepts != nil {
		if err := d.accept(op, r.accepts, parameters); err != nil {
			return err
		}
	} else {
		op.Parameters = parameterRefs(parameters)
	}

	own := map[int]bool{}

	for _, resp := range r.responses {
		ref, err := d.response(resp)
		if err != nil {
			return err
		}

		own[resp.status] = true
		op.Responses.Set(strconv.Itoa(resp.status), ref)
	}

	if r.accepts != nil && !own[http.StatusUnprocessableEntity] {
		op.Responses.Set(strconv.Itoa(http.StatusUnprocessableEntity), validationResponse())
	}

	if len(r.guards) > 0 {
		if err := d.secure(op, key, r.guards, own[http.StatusUnauthorized]); err != nil {
			return err
		}
	}

	op.Responses.Set("default", problemResponse())

	d.operations[routeKey(info.Method, path)] = op

	if r.operationID != "" {
		d.explicit[r.operationID] = key
	}

	return nil
}

// accept describes the request of an operation accepting t: its parameters, refining the path's, and its body.
func (d *Document) accept(op *openapi3.Operation, t reflect.Type, path []*openapi3.Parameter) error {
	req, err := d.schemas.request(t)
	if err != nil {
		return err
	}

	if err = d.schemas.checkNested(t, true); err != nil {
		return err
	}

	byName := map[string]*openapi3.Parameter{}

	for _, p := range path {
		byName[p.Name] = p
	}

	params := path

	for _, p := range req.parameters {
		if p.In == openapi3.ParameterInPath {
			if existing, ok := byName[p.Name]; ok {
				existing.Schema = p.Schema
				existing.Description = p.Description
			}

			continue
		}

		params = append(params, p)
	}

	op.Parameters = parameterRefs(params)

	if req.body != nil {
		op.RequestBody = &openapi3.RequestBodyRef{Value: &openapi3.RequestBody{
			Content: content(d.mediaTypes(t, true), req.body),
		}}
	}

	return nil
}

// response describes one of a route's responses.
func (d *Document) response(r response) (*openapi3.ResponseRef, error) {
	desc := statusText(r.status)
	resp := &openapi3.Response{Description: &desc}

	if r.t != nil {
		ref, err := d.schemas.generate(r.t)
		if err != nil {
			return nil, err
		}

		if err = d.schemas.checkNested(r.t, false); err != nil {
			return nil, err
		}

		resp.Content = content(d.mediaTypes(r.t, false), ref)
	}

	return &openapi3.ResponseRef{Value: resp}, nil
}

// securityScheme is a security scheme a guarded route reported: its definition decoded as plain JSON values, for
// comparing, and as an OpenAPI Security Scheme Object, with the route that reported it first.
type securityScheme struct {
	value  any
	scheme *openapi3.SecurityScheme
	route  string
}

// secure documents the security of the operation of route, guarded by guards: each scheme a guard reports goes under
// the components, the operation's security lists one requirement for each scheme every guard reports, sorted by name,
// then the empty requirement when every guard is optional, and a 401 problem response is added unless the route
// describes its own. It fails for a malformed scheme, a scheme defined differently before, and guards sharing no
// scheme while one is required.
func (d *Document) secure(op *openapi3.Operation, route string, guards []Guard, own401 bool) error {
	var shared map[string]bool

	optional := true

	for i, g := range guards {
		schemes := g.SecuritySchemes()
		names := make(map[string]bool, len(schemes))

		for _, name := range slices.Sorted(maps.Keys(schemes)) {
			if err := d.addScheme(name, schemes[name], route); err != nil {
				return err
			}

			names[name] = true
		}

		if i == 0 {
			shared = names
		}

		maps.DeleteFunc(shared, func(name string, _ bool) bool { return !names[name] })

		optional = optional && g.Optional()
	}

	if len(shared) == 0 && !optional {
		return fmt.Errorf("%w: %s's guards share no security scheme", ErrUnreachableRoute, route)
	}

	security := make(openapi3.SecurityRequirements, 0, len(shared)+1)

	for _, name := range slices.Sorted(maps.Keys(shared)) {
		security = append(security, openapi3.NewSecurityRequirement().Authenticate(name))
	}

	if optional {
		security = append(security, openapi3.NewSecurityRequirement())
	}

	op.Security = &security

	if !own401 {
		op.Responses.Set(strconv.Itoa(http.StatusUnauthorized), unauthorizedResponse())
	}

	return nil
}

// addScheme lists the security scheme name, defined by def, which route's guard reported, failing for a name outside
// OpenAPI's component-name pattern, a definition that isn't a JSON object or a valid Security Scheme Object, and one
// that differs, as a JSON value, from the name's definition listed before.
func (d *Document) addScheme(name string, def json.RawMessage, route string) error {
	if !securitySchemeName(name) {
		return fmt.Errorf("%w: %q for %s: name outside ^[a-zA-Z0-9.\\-_]+$", ErrInvalidSecurityScheme, name, route)
	}

	var value any

	if err := json.Unmarshal(def, &value); err != nil {
		return fmt.Errorf("%w: %q for %s: %w", ErrInvalidSecurityScheme, name, route, err)
	}

	if _, ok := value.(map[string]any); !ok {
		return fmt.Errorf("%w: %q for %s: not a JSON object", ErrInvalidSecurityScheme, name, route)
	}

	scheme := &openapi3.SecurityScheme{}

	if err := json.Unmarshal(def, scheme); err != nil {
		return fmt.Errorf("%w: %q for %s: %w", ErrInvalidSecurityScheme, name, route, err)
	}

	if err := scheme.Validate(context.Background(), openapi3.IsOpenAPI31OrLater()); err != nil {
		return fmt.Errorf("%w: %q for %s: %w", ErrInvalidSecurityScheme, name, route, err)
	}

	if listed, ok := d.security[name]; ok {
		if !reflect.DeepEqual(listed.value, value) {
			return fmt.Errorf("%w: %q for %s and %s", ErrSecuritySchemeClash, name, listed.route, route)
		}

		return nil
	}

	d.security[name] = &securityScheme{value: value, scheme: scheme, route: route}

	return nil
}

// securitySchemes returns the document's security schemes, or nil when no guarded route reported one.
func (d *Document) securitySchemes() openapi3.SecuritySchemes {
	if len(d.security) == 0 {
		return nil
	}

	schemes := make(openapi3.SecuritySchemes, len(d.security))

	for name, s := range d.security {
		schemes[name] = &openapi3.SecuritySchemeRef{Value: s.scheme}
	}

	return schemes
}

// unauthorizedResponse returns the 401 response a guarded operation documents: a problem.
func unauthorizedResponse() *openapi3.ResponseRef {
	desc := http.StatusText(http.StatusUnauthorized)

	return &openapi3.ResponseRef{Value: &openapi3.Response{
		Description: &desc,
		Content: content(
			[]string{httpproblem.ContentType},
			openapi3.NewSchemaRef(componentPrefix+problemComponent, nil),
		),
	}}
}

// securitySchemeName reports whether name matches OpenAPI's component-name pattern, ^[a-zA-Z0-9.\-_]+$.
func securitySchemeName(name string) bool {
	if name == "" {
		return false
	}

	for i := range len(name) {
		switch c := name[i]; {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '-', c == '_':
		default:
			return false
		}
	}

	return true
}

// content returns the content of a body of schema ref in each of mediaTypes.
func content(mediaTypes []string, ref *openapi3.SchemaRef) openapi3.Content {
	c := make(openapi3.Content, len(mediaTypes))

	for _, mt := range mediaTypes {
		c[mt] = &openapi3.MediaType{Schema: ref}
	}

	return c
}

// statusText returns the description of a response with status.
func statusText(status int) string {
	if text := http.StatusText(status); text != "" {
		return text
	}

	return "Status " + strconv.Itoa(status)
}

// routeKey identifies a route within a router.
func routeKey(method, path string) string {
	return method + " " + path
}

// components returns a copy of the document's components.
func (d *Document) components() openapi3.Schemas {
	return maps.Clone(d.schemas.components)
}

// isNil reports whether v is nil, or a nil pointer, func, map, slice or channel behind an interface.
func isNil(v any) bool {
	if v == nil {
		return true
	}

	rv := reflect.ValueOf(v)

	switch rv.Kind() { //nolint:exhaustive // Only kinds that can be nil are checked; the rest never are.
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan, reflect.Interface:
		return rv.IsNil()
	default:
		return false
	}
}
