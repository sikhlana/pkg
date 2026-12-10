// Package lock hands out named lease locks, so only one of several processes runs a piece of work at a time. Locks
// live in the store of a connector the operator selects by name from those the app registers with [ProvideConnector];
// the built-in local connector excludes owners within one process only.
package lock
