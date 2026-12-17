// Package lock hands out named lease locks, so only one of several processes runs a piece of work at a time. Locks
// live in a store the operator selects by name from those the app registers with [ProvideStore]; the local store,
// which the app registers with [ProvideLocal], excludes owners within one process only.
package lock
