// Package lock hands out named lease locks, so only one of several processes runs a piece of work at a time. Locks
// live in a store the operator picks by name among those the app lists with [ProvideStore]; the memory store, which the
// app lists with [ProvideMemory], excludes owners within one process only.
package lock
