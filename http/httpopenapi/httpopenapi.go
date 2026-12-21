// Package httpopenapi serves an OpenAPI 3.1 document of an httprouter server's routes on that server's own router,
// built from the Go structs, and through the protobuf subpackage the proto messages, its handlers already accept and
// return. One ProvideServer call stands in for httprouter.ProvideServer: its handlers record their routes through the
// server's Document, and the document is served at the Settings' path.
package httpopenapi
