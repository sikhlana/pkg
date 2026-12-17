// Package grpcserver serves gRPC services on an fx app's httpserver servers through connect-go v2. One ProvideServer
// call declares an httpserver server, its spec and the services it serves; the server then runs and takes middleware
// through httpserver under the same name. Every server answers the gRPC, gRPC-Web and Connect protocols, over
// unencrypted HTTP/2 without TLS and HTTP/2 through ALPN with it, bounds each call by its deadline and its maximum call
// duration, ends open streams with Unavailable when the server shuts down, keeps internal error text off the
// wire and logs it, and names httpserver's request span after the procedure.
package grpcserver
