// Package redisclient builds Redis clients for an fx app: a single node, a cluster or a Sentinel-managed primary,
// chosen by the config as go-redis chooses. An app declares its clients once, by name, and each is built only where
// it's injected, pinged when the app starts and closed when it stops. A client built by hand through the Provider
// belongs to its caller. Clients are built from a Spec: the operator's Config, as separate fields, and the developer's
// Settings. They re-read a file-backed password for every new connection, and bound each command by its context's
// deadline: alone on a single node, and also by DefaultTopologyTimeout on a cluster or Sentinel unless the Settings set
// a read or write timeout. A cancelled context with no deadline doesn't interrupt a blocking read. They're
// instrumented when the app has telemetry.
package redisclient
