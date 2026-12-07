// Package mysqlclient builds MySQL connection pools, as database/sql's *sql.DB, for an fx app. An app declares its
// pools once, by name, and each is built only where it's injected, pinged when the app starts and closed when it
// stops. A pool built by hand through the Provider, such as one per tenant, belongs to its caller. Pools take their
// settings from separate config fields, re-read a file-backed password for every new connection, scan times in UTC,
// and are instrumented when the app has telemetry.
package mysqlclient
