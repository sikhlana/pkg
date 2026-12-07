// Package httpbroadcast is a broadcast connector that carries frames over HTTP between a service's replicas, each
// running a server of its own. Each broadcast resolves a headless service's DNS name afresh and posts the frame to
// every address it finds, retrying only a peer that certainly didn't receive it; a peer accepts a frame only from a
// peer presenting a verified client certificate or a pre-shared key, and answers before any subscriber runs. Its
// Module registers the connector as http, for broadcast's mode to select.
package httpbroadcast
