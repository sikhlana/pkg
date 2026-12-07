// Package amqpclient builds AMQP 0-9-1 connections for an fx app, on go-rabbitmq, so publishers and consumers built
// on them recover their channels, confirms and consumers when the connection drops. An app declares its connections
// once, by name, and each is built only where it's injected, connected as it's built and closed when the app stops. A
// connection built by hand through the Provider belongs to its caller. Connections take their settings from separate
// config fields, try their addresses in turn, reconnect on their own with backoff, re-read a file-backed password on
// every connect, and verify each broker under its own name over TLS.
package amqpclient
