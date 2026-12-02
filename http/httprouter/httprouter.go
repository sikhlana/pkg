// Package httprouter routes HTTP for an fx app's servers on Echo v5. One ProvideServer call declares an httpserver
// server, its router settings and the handlers that mount its routes; the server then runs and takes middleware
// through httpserver under the same name. Every router gets the same request handling: trailing-slash removal, panic
// recovery, opt-in CORS and CSRF, a body limit and a context timeout, with errors rendered as RFC 9457 problem
// details and the matched route reported to the request's trace span.
package httprouter
