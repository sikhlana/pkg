// Package httpnegotiation negotiates HTTP content for an fx app's routers and REST clients: request bodies decode by
// their Content-Type, responses encode by the request's Accept header, and codecs plug in once, through CodecGroup,
// for the whole app. Codecs claiming one media type form a chain by their order, and the first that can take a value
// handles it. Module plugs in the standard JSON codec and the text codec; the protobuf subpackage adds protobuf and
// the proto3 JSON mapping. The package imports neither Echo nor resty; http/httprouter and http/httprestclient
// collect the codecs and use them.
package httpnegotiation
