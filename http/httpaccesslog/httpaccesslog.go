// Package httpaccesslog logs a line for each request on the httpserver servers an app adds it to, whichever layer
// answered it: the route and the RPC that httprouter and grpcserver report, the status the caller understands, and the
// request's values masked unless the developer lists their names as safe to show. It never logs the path.
package httpaccesslog
