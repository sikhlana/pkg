package httpopenapi

import (
	"errors"

	"go.saifmahmud.name/pkg/http/httprouter"
)

var (
	// ErrInvalidName fails startup for a [ProvideServer] given an empty name, or one with a character other than a
	// lowercase letter, a digit, "-" or "_". It's httprouter.ErrInvalidName, which ProvideServer's httprouter server
	// checks. The error carries the name.
	ErrInvalidName = httprouter.ErrInvalidName

	// ErrInvalidBuild fails startup, in every command, for a [ProvideServer] spec constructor that isn't a func
	// returning an httprouter.Spec, optionally followed by an error, such as one returning the router's Config. It's
	// httprouter.ErrInvalidBuild, which ProvideServer's httprouter server checks. The error names the server and the
	// types.
	ErrInvalidBuild = httprouter.ErrInvalidBuild

	// ErrUnrepresentableRoute is a route recorded through a Group that OpenAPI has no place for: a method other than
	// GET, PUT, POST, DELETE, OPTIONS, HEAD, PATCH and TRACE, or a path with a match-any "*". It fails the router's
	// build, through httprouter.ErrRouteRegistration. The error carries the method and path.
	ErrUnrepresentableRoute = errors.New("route openapi can't represent")

	// ErrUndescribableType is a route type with no JSON schema, such as a func or a channel, or one that is or reaches a
	// type containing itself through pointers, slices and maps alone, such as type Tree map[string]Tree. A named struct
	// in the cycle makes the type describable, so name an unnamed one. It fails the router's build, through
	// httprouter.ErrRouteRegistration. The error carries the route and the type.
	ErrUndescribableType = errors.New("type without a json schema")

	// ErrComponentClash is two different types that would be listed under one component name, such as two
	// function-local types of one name in one package; give them distinct names. It fails the router's build, through
	// httprouter.ErrRouteRegistration. The error carries the name, both types and the routes that reached them.
	ErrComponentClash = errors.New("two types under one component name")

	// ErrDuplicateOperationID is an operation id given to two routes. It fails the router's build, through
	// httprouter.ErrRouteRegistration. The error carries the id and both routes.
	ErrDuplicateOperationID = errors.New("duplicate operation id")

	// ErrNestedProtoWithoutJSON is a proto message a route reaches below its top level, such as a slice element, a map
	// value or a struct field, whose type lacks the JSON method its direction needs: MarshalJSON in a response type,
	// UnmarshalJSON in an accepted type. httpnegotiation's protojson codec takes only a top-level message, so
	// encoding/json writes a nested one in a shape the document wouldn't describe. Use a proto message that holds it,
	// such as a list message, or generate JSON methods for it with a JSON plugin. It fails the router's build, through
	// httprouter.ErrRouteRegistration. The error carries the route and the message.
	ErrNestedProtoWithoutJSON = errors.New("nested proto message without json methods")

	// ErrConflictingPaths is two routes whose paths differ only in their parameters' names, such as /r/:id and
	// /r/:rid, which OpenAPI can't tell apart. It fails the document's assembly, which is logged once and answered with
	// a 500 problem. The error carries both routes.
	ErrConflictingPaths = errors.New("paths differing only in parameter names")

	// ErrNotPluggedIn is a proto message reached by a route when no schema source describes it, because the
	// httpopenapi/protobuf module isn't listed; list it. It fails the router's build, through
	// httprouter.ErrRouteRegistration. The error carries the route and the message's type.
	ErrNotPluggedIn = errors.New("proto message without a schema source")

	// ErrInvalidSecurityScheme is a security scheme a route's Guarded guard reports whose name falls outside OpenAPI's
	// component-name pattern, ^[a-zA-Z0-9.\-_]+$, whose definition isn't a JSON object, or whose definition isn't a
	// valid OpenAPI Security Scheme Object. It fails the router's build, through httprouter.ErrRouteRegistration. The
	// error carries the scheme and the route.
	ErrInvalidSecurityScheme = errors.New("invalid security scheme")

	// ErrSecuritySchemeClash is two Guarded guards reporting one security scheme name with definitions that differ as
	// JSON values; member order doesn't count. It fails the router's build, through httprouter.ErrRouteRegistration.
	// The error carries the scheme and the routes that reached each definition.
	ErrSecuritySchemeClash = errors.New("two definitions of one security scheme")

	// ErrUnreachableRoute is a route whose Guarded guards share no security scheme, at least one of them required. Every
	// guard checks the one credential a request sends, so no request can pass them all. It fails the router's build,
	// through httprouter.ErrRouteRegistration. The error carries the route.
	ErrUnreachableRoute = errors.New("route no request can pass")
)
