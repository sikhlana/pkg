// Package httpclient builds outbound net/http clients for an fx app. An app declares its clients once, by name, and
// each is built only where it's injected, from operator config: timeouts, connection pool limits, rotating TLS from
// tls/tlsconfig and a proxy taken from config alone, never from the environment. Each client has its own ordered
// middleware chain around its transport.
package httpclient
