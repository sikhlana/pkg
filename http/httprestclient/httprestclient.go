// Package httprestclient builds REST clients for an fx app on resty, as a layer over http/httpclient. One call
// declares a client by name with its base URL and retry policy, and the httpclient client of the same name, built from
// the same config block, carries its requests, so the transport, TLS, proxy and RoundTripper middleware stay
// httpclient's.
package httprestclient
