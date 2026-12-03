// Package httpnegotiation negotiates HTTP content for an fx app's routers and REST clients: request bodies decode by
// their Content-Type, responses encode by the request's Accept header, and codecs such as protobuf plug in once,
// through CodecGroup, for the whole app. JSON and a text binder are built in. The package imports neither Echo nor
// resty; http/httprouter and http/httprestclient collect the codecs and use them.
package httpnegotiation
