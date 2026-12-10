// Package locktest holds test helpers for lock. [Conformance] proves a store honours lock's [lock.Store] contract,
// for store authors. [Fake] stands in for an app's store in its tests: it locks within the process until a test holds
// a name for another owner or makes the store fail.
package locktest
